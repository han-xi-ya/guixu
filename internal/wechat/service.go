package wechat

// service.go 是微信 ClawBot 的门面：多账号管理、扫码绑定、监听生命周期、
// 收发（文字/图片/文件）与入站附件的预览/打开/保存。
//
// 与旧实现的口径差（归墟装配纪律）：
//   - 无事件总线：状态变化经 OnUpdate 回调（装配层挂 Invalidator.Post）；
//   - 无对话框 RPC：保存固定落"下载"目录并回报路径；发送附件收本地路径（界面输入框）；
//   - 打开/定位文件是注入的平台能力（procexec），本包不碰平台层；
//   - 聊天记录只活在内存（每账号有界），不落盘——脱敏口径比旧版更紧。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"time"

	"guixu/internal/ledger"
)

// 各外呼通道的超时（一处收口；改值须同时确认腾讯侧长轮询上限）。
const (
	qrCodeFetchTimeout  = 15 * time.Second
	qrStatusPollTimeout = 40 * time.Second
	contextTokenTimeout = 30 * time.Second
	sendTextTimeout     = 15 * time.Second
	sendImageTimeout    = 60 * time.Second
	sendFileTimeout     = 120 * time.Second
	chatLogMax          = 300
)

// ChatEntry 是界面聊天流的一条（received/sent 共用；数值字段后端算好，
// SizeText 走 ledger.SizeText 单源——界面不许自己换算）。
type ChatEntry struct {
	AccountID       string `json:"accountId"`
	Outgoing        bool   `json:"outgoing"`
	From            string `json:"from"`
	Type            int    `json:"type"` // 1 文字 2 图片 4 文件
	Text            string `json:"text,omitempty"`
	FileName        string `json:"fileName,omitempty"`
	FileSize        int64  `json:"fileSize,omitempty"`
	SizeText        string `json:"sizeText,omitempty"`
	AttachmentID    string `json:"attachmentId,omitempty"`
	Downloadable    bool   `json:"downloadable,omitempty"`
	AttachmentError string `json:"attachmentError,omitempty"`
	Time            string `json:"time"`
}

// AccountView 是账号行展示数据（监听态由服务合并；token 不回显给界面）。
type AccountView struct {
	ID                    string
	RemarkName            string
	IlinkBotID            string
	IlinkUserID           string
	TargetUserID          string
	BaseURL               string
	CreatedAt             string
	HasContextToken       bool
	ContextTokenUpdatedAt string
	IsListening           bool
}

// Service 微信 ClawBot 服务门面。
type Service struct {
	store         *Store
	attachments   *attachmentStore
	defaultClient *Client
	// clients 按 baseURL 缓存自定义网关 Client（每枚自带连接池，现建会作废 keep-alive）。
	clientMu  sync.Mutex
	clients   map[string]*Client
	mu        sync.RWMutex
	listeners map[string]*Listener
	// 扫码绑定现场：qrcode → 轮询覆盖主机（scaned_but_redirect 的 IDC 重定向）。
	qrMu       sync.Mutex
	qrPollBase map[string]string
	logMu      sync.Mutex
	chat       map[string][]ChatEntry
	// 注入的平台能力（装配层接线；nil 时对应动作如实报错，不演成功）。
	OpenFile     func(path string) error
	RevealFile   func(path string) error
	DownloadsDir func() string
	// OnUpdate 在任何界面可见状态变化后回调（消息/令牌/监听态/发送结果）。
	OnUpdate func()
	// OnInbound 在入站消息写入聊天流后回调（监听协程上；装配层据此发系统通知）。
	// 必须在 Start 之前接好；nil 时消息照常进聊天流与缓冲。
	OnInbound func(InboundMessage)
}

// NewService 造服务；构造无网络 IO。openDir 给受管附件明文目录
// （传 `<root>/wechat`），空则回落系统临时目录。
func NewService(store *Store, openDir string) *Service {
	baseURL := defaultBaseURL
	if accs, err := store.Accounts(); err == nil {
		for _, a := range accs {
			if strings.TrimSpace(a.BaseURL) != "" {
				baseURL = a.BaseURL
				break
			}
		}
	}
	s := &Service{
		store:         store,
		attachments:   newAttachmentStore(openDir),
		defaultClient: NewClient(baseURL),
		clients:       make(map[string]*Client),
		listeners:     make(map[string]*Listener),
		qrPollBase:    make(map[string]string),
		chat:          make(map[string][]ChatEntry),
	}
	return s
}

// Start 为所有已绑定凭据的账号拉起监听（装配层在窗口生命周期起点调用）。
func (s *Service) Start() {
	accounts, err := s.store.Accounts()
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if acc.BotToken != "" {
			_ = s.StartAccountListener(acc.ID)
		}
	}
}

// StopAll 停尽所有监听（窗口退出时调用）。
func (s *Service) StopAll() {
	s.mu.Lock()
	ls := make([]*Listener, 0, len(s.listeners))
	for _, l := range s.listeners {
		ls = append(ls, l)
	}
	s.mu.Unlock()
	for _, l := range ls {
		l.Stop()
	}
	s.attachments.clear()
}

func (s *Service) notify() {
	if s.OnUpdate != nil {
		s.OnUpdate()
	}
}

// getClientForAccount 取用特定 baseURL 的 Client（官方端点复用 defaultClient）。
func (s *Service) getClientForAccount(baseURL string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" || baseURL == s.defaultClient.baseURL {
		return s.defaultClient
	}
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if c, ok := s.clients[baseURL]; ok {
		return c
	}
	c := NewClient(baseURL)
	s.clients[baseURL] = c
	return c
}

// Accounts 返回账号视图清单（含监听态）。
func (s *Service) Accounts() []AccountView {
	accounts, err := s.store.Accounts()
	if err != nil {
		accounts = nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AccountView, 0, len(accounts))
	for _, acc := range accounts {
		live := false
		if l, ok := s.listeners[acc.ID]; ok {
			live = l.IsRunning()
		}
		out = append(out, AccountView{
			ID: acc.ID, RemarkName: acc.RemarkName, IlinkBotID: acc.IlinkBotID,
			IlinkUserID: acc.IlinkUserID, TargetUserID: acc.TargetUserID,
			BaseURL: acc.BaseURL, CreatedAt: acc.CreatedAt,
			HasContextToken: acc.ContextToken != "", ContextTokenUpdatedAt: acc.ContextTokenUpdatedAt,
			IsListening: live,
		})
	}
	return out
}

// GetLoginQRCode 获取微信登录二维码。画进二维码图形的内容取 QRInfo.ScanContent()
// （qrcode_img_content 绑定链接，实测为空才回退 token）；QRCode 只作轮询参数，
// 直接拿 QRCode 画码会扫出裸文本、微信不进入绑定流程（旧版连不上的真因）。
func (s *Service) GetLoginQRCode() (*QRInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), qrCodeFetchTimeout)
	defer cancel()
	info, err := s.defaultClient.FetchLoginQRCode(ctx)
	if err != nil {
		return nil, err
	}
	// 新一轮绑定现场：旧码积累的轮询重定向主机全部作废（同一时刻只有一张码在轮）。
	s.qrMu.Lock()
	s.qrPollBase = make(map[string]string)
	s.qrMu.Unlock()
	return info, nil
}

// CheckQRStatus 轮询二维码状态（词表见 models.go QRStatus* 常量，Status 原样透传）；
// confirmed 时落账并补启监听；scaned_but_redirect 时记住 redirect_host，
// 后续轮询切过去（IDC 重定向）；终态（confirmed/expired/binded_redirect/verify_code_blocked）
// 清理该码的重定向记录。
func (s *Service) CheckQRStatus(qrcode, remarkName string) (*QRStatus, error) {
	qrcode = strings.TrimSpace(qrcode)
	if qrcode == "" {
		return nil, fmt.Errorf("qrcode 不能为空")
	}
	s.qrMu.Lock()
	base := s.qrPollBase[qrcode]
	s.qrMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), qrStatusPollTimeout)
	defer cancel()
	res, err := s.defaultClient.PollQRStatusOn(ctx, base, qrcode)
	if err != nil {
		return nil, err
	}

	switch res.Status {
	case QRStatusScanedRedirect:
		if host := strings.TrimSpace(res.RedirectHost); host != "" {
			s.qrMu.Lock()
			if s.qrPollBase == nil {
				s.qrPollBase = make(map[string]string)
			}
			s.qrPollBase[qrcode] = host
			s.qrMu.Unlock()
		}
	case QRStatusConfirmed, QRStatusExpired, QRStatusBindedRedirect, QRStatusVerifyCodeBlocked:
		s.forgetQR(qrcode)
	}

	if res.Status == QRStatusConfirmed {
		if res.BotToken == "" || res.IlinkBotID == "" {
			// 官方把"confirmed 但缺凭证"按登录失败处理；如实报错，不落半套账。
			return res, fmt.Errorf("服务端回 confirmed 但未给出 bot_token/ilink_bot_id，绑定未完成")
		}
		accountID := cleanID(res.IlinkBotID)
		remark := strings.TrimSpace(remarkName)
		if remark == "" {
			if res.IlinkUserID != "" {
				remark = fmt.Sprintf("微信助手 (%s)", res.IlinkUserID)
			} else {
				remark = fmt.Sprintf("微信 ClawBot (%s)", accountID)
			}
		}
		acc := Account{
			ID: accountID, RemarkName: remark, BotToken: res.BotToken,
			IlinkBotID: res.IlinkBotID, IlinkUserID: res.IlinkUserID,
			TargetUserID: res.IlinkUserID, BaseURL: res.BaseURL, CreatedAt: nowStr(),
		}
		_ = s.store.Upsert(acc)
		go func() { _ = s.StartAccountListener(accountID) }()
		s.notify()
	}
	return res, nil
}

// forgetQR 清掉一枚二维码的轮询重定向记录（终态后不再复用）。
func (s *Service) forgetQR(qrcode string) {
	s.qrMu.Lock()
	delete(s.qrPollBase, qrcode)
	s.qrMu.Unlock()
}

// RenameAccount 更新备注名。
func (s *Service) RenameAccount(id, remarkName string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("账号 ID 不能为空")
	}
	remarkName = strings.TrimSpace(remarkName)
	if remarkName == "" {
		return fmt.Errorf("备注名不能为空")
	}
	err := s.store.Update(func(list *[]Account) error {
		for i := range *list {
			if (*list)[i].ID == id {
				(*list)[i].RemarkName = remarkName
			}
		}
		return nil
	})
	s.notify()
	return err
}

// SetTargetUserID 写账号的默认目标用户（空串 = 清除，发送时回落 ilinkUserId）；
// 页面「目标用户」内联编辑的持久化落点，对齐 hanxi 的 UpdateAccount 语义。
func (s *Service) SetTargetUserID(id, target string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("账号 ID 不能为空")
	}
	target = strings.TrimSpace(target)
	found := false
	err := s.store.Update(func(list *[]Account) error {
		for i := range *list {
			if (*list)[i].ID == id {
				(*list)[i].TargetUserID = target
				found = true
			}
		}
		if !found {
			return fmt.Errorf("账号不存在：%s", id)
		}
		return nil
	})
	s.notify()
	return err
}

// DeleteAccount 删除账号：停监听、回收附件、销账。
func (s *Service) DeleteAccount(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("账号 ID 不能为空")
	}
	s.stopAccountListener(id)
	s.attachments.deleteAccount(id)
	s.logMu.Lock()
	delete(s.chat, id)
	s.logMu.Unlock()
	err := s.store.Delete(id)
	s.notify()
	return err
}

// StartAccountListener 启动指定账号的后台监听。
func (s *Service) StartAccountListener(accountID string) error {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return fmt.Errorf("账号 ID 不能为空")
	}
	acc, ok := s.store.AccountByID(accountID)
	if !ok {
		return fmt.Errorf("未找到指定微信账号: %s", accountID)
	}
	if acc.BotToken == "" {
		return fmt.Errorf("该账号尚未绑定有效凭据")
	}
	l := s.listenerFor(acc)
	err := l.Start()
	s.notify()
	return err
}

// listenerFor 懒建账号监听器并挂回调（同一账号复用同一枚）。
func (s *Service) listenerFor(acc Account) *Listener {
	s.mu.Lock()
	l, exists := s.listeners[acc.ID]
	if !exists {
		client := s.getClientForAccount(acc.BaseURL)
		l = NewListener(acc.ID, client, s.store, s.attachments)
		l.OnMessage = func(m InboundMessage) {
			s.appendChat(ChatEntry{
				AccountID: m.AccountID, From: m.From, Type: m.Type, Text: m.Text,
				FileName: m.FileName, FileSize: m.FileSize, SizeText: ledger.SizeText(m.FileSize),
				AttachmentID: m.AttachmentID, Downloadable: m.Downloadable,
				AttachmentError: m.AttachmentError, Time: m.Time,
			})
			// 入站消息同样要催帧，且在落账之后：只靠 OnToken 催帧会在追加前唤醒界面，
			// 且无 context_token 的消息（部分入站事件）不会触发 OnToken。
			s.notify()
			if s.OnInbound != nil {
				s.OnInbound(m)
			}
		}
		l.OnToken = func(_, _, _, _ string) { s.notify() }
		s.listeners[acc.ID] = l
	}
	s.mu.Unlock()
	return l
}

// StopAccountListener 停止指定账号监听。
func (s *Service) StopAccountListener(accountID string) error {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return fmt.Errorf("账号 ID 不能为空")
	}
	s.stopAccountListener(accountID)
	s.notify()
	return nil
}

func (s *Service) stopAccountListener(accountID string) bool {
	s.mu.Lock()
	l, exists := s.listeners[accountID]
	s.mu.Unlock()
	if exists && l != nil {
		l.Stop()
		return true
	}
	return false
}

// RefreshContextToken 手动拉取一轮 updates，刷新会话令牌。
func (s *Service) RefreshContextToken(accountID string) (string, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return "", fmt.Errorf("请指定要刷新的账号 ID")
	}
	acc, ok := s.store.AccountByID(accountID)
	if !ok || acc.BotToken == "" {
		return "", fmt.Errorf("账号凭据无效或未找到")
	}
	l := s.listenerFor(acc)
	ctx, cancel := context.WithTimeout(context.Background(), contextTokenTimeout)
	defer cancel()
	token, err := l.FetchUpdatesOnce(ctx, acc.BotToken)
	if err != nil {
		return "", err
	}
	if token == "" {
		return "", fmt.Errorf("未获取到 context_token，请确保手机微信已向 ClawBot 发送任意消息")
	}
	s.notify()
	return token, nil
}

// RemarkName 返回账号备注名（系统通知标题用；未知账号返回空串）。
func (s *Service) RemarkName(accountID string) string {
	if acc, ok := s.store.AccountByID(accountID); ok {
		return acc.RemarkName
	}
	return ""
}

// resolveAccount 归一"账号 + 目标"：空账号取第一枚已绑定；空目标按
// TargetUserID → IlinkUserID 回落。
func (s *Service) resolveAccount(accountID, toUserID string) (Account, string, error) {
	accountID = strings.TrimSpace(accountID)
	var acc Account
	if accountID != "" {
		var ok bool
		acc, ok = s.store.AccountByID(accountID)
		if !ok {
			return acc, "", fmt.Errorf("未找到指定微信账号: %s", accountID)
		}
	} else {
		accounts, _ := s.store.Accounts()
		if len(accounts) > 0 {
			acc = accounts[0]
		}
	}
	if acc.BotToken == "" {
		return acc, "", fmt.Errorf("未登录，请先扫码绑定微信账号")
	}
	if acc.ContextToken == "" {
		return acc, "", fmt.Errorf("未获取到 context_token，请先在手机微信给 ClawBot 发送一条任意消息以建立会话")
	}
	toUserID = strings.TrimSpace(toUserID)
	if toUserID == "" {
		toUserID = acc.TargetUserID
	}
	if toUserID == "" {
		toUserID = acc.IlinkUserID
	}
	if toUserID == "" {
		return acc, "", fmt.Errorf("请提供目标用户 ID (To User ID)")
	}
	return acc, toUserID, nil
}

// SendText 发送文字消息（账号为空取第一枚；目标为空按账号默认回落）。
func (s *Service) SendText(accountID, toUserID, text string) error {
	acc, to, err := s.resolveAccount(accountID, toUserID)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("消息内容不能为空")
	}
	client := s.getClientForAccount(acc.BaseURL)
	ctx, cancel := context.WithTimeout(context.Background(), sendTextTimeout)
	defer cancel()
	if err := client.SendTextMessage(ctx, acc.BotToken, acc.ContextToken, to, text); err != nil {
		return err
	}
	s.appendChat(ChatEntry{AccountID: acc.ID, Outgoing: true, Type: 1, Text: text, Time: nowStr()})
	s.notify()
	return nil
}

// SendImage 发送图片（本地路径，先传 CDN 再发凭据）。
func (s *Service) SendImage(accountID, toUserID, filePath string) error {
	acc, to, err := s.resolveAccount(accountID, toUserID)
	if err != nil {
		return err
	}
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return fmt.Errorf("图片文件路径不能为空")
	}
	if !isPreviewableImageName(filePath) {
		return fmt.Errorf("所选文件不是受支持的图片（png/jpg/jpeg/gif/bmp/webp）")
	}
	client := s.getClientForAccount(acc.BaseURL)
	ctx, cancel := context.WithTimeout(context.Background(), sendImageTimeout)
	defer cancel()
	if err := client.SendImageMessage(ctx, acc.BotToken, acc.ContextToken, to, filePath); err != nil {
		return err
	}
	entry := ChatEntry{
		AccountID: acc.ID, Outgoing: true, Type: 2,
		FileName: filepath.Base(filePath), Time: nowStr(),
	}
	// 发成即把源文件登记为本地附件：会话流里的出站图片与入站同款卡片
	// （缩略自动出、可复制/打开/定位），数据直接读本地盘，不回流 CDN。
	if id, err := s.attachments.registerLocal(acc.ID, entry.FileName, filePath, kindImage); err == nil {
		entry.AttachmentID = id
		if info, statErr := os.Stat(filePath); statErr == nil {
			entry.FileSize = info.Size()
			entry.SizeText = ledger.SizeText(info.Size())
		}
	}
	s.appendChat(entry)
	s.notify()
	return nil
}

// SendFile 发送文件附件。
func (s *Service) SendFile(accountID, toUserID, filePath string) error {
	acc, to, err := s.resolveAccount(accountID, toUserID)
	if err != nil {
		return err
	}
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return fmt.Errorf("文件路径不能为空")
	}
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("文件不存在或不是普通文件：%s", filePath)
	}
	if info.Size() > maxOutgoingAttachmentBytes {
		return fmt.Errorf("附件超过 %d MB，当前加密上传方式不支持", maxOutgoingAttachmentBytes>>20)
	}
	client := s.getClientForAccount(acc.BaseURL)
	ctx, cancel := context.WithTimeout(context.Background(), sendFileTimeout)
	defer cancel()
	if err := client.SendFileMessage(ctx, acc.BotToken, acc.ContextToken, to, filePath); err != nil {
		return err
	}
	entry := ChatEntry{
		AccountID: acc.ID, Outgoing: true, Type: 4,
		FileName: filepath.Base(filePath), FileSize: info.Size(),
		SizeText: ledger.SizeText(info.Size()), Time: nowStr(),
	}
	if id, regErr := s.attachments.registerLocal(acc.ID, entry.FileName, filePath, kindFile); regErr == nil {
		entry.AttachmentID = id
	}
	s.appendChat(entry)
	s.notify()
	return nil
}

// Chat 返回某账号的聊天记录快照（有界，旧→新）。
func (s *Service) Chat(accountID string) []ChatEntry {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	out := make([]ChatEntry, len(s.chat[accountID]))
	copy(out, s.chat[accountID])
	return out
}

func (s *Service) appendChat(e ChatEntry) {
	s.logMu.Lock()
	s.chat[e.AccountID] = append(s.chat[e.AccountID], e)
	if len(s.chat[e.AccountID]) > chatLogMax {
		s.chat[e.AccountID] = s.chat[e.AccountID][len(s.chat[e.AccountID])-chatLogMax:]
	}
	s.logMu.Unlock()
	s.notify()
}

// PreviewInboundImage 下载解密入站图片，返回明文字节（界面解码成位图上屏）。
func (s *Service) PreviewInboundImage(attachmentID string) ([]byte, error) {
	attachment, ok := s.attachments.get(strings.TrimSpace(attachmentID))
	if !ok {
		return nil, fmt.Errorf("附件不存在或已过期")
	}
	if attachment.Kind != kindImage {
		return nil, fmt.Errorf("该附件不是图片消息")
	}
	ctx, cancel := attachmentTimeout()
	defer cancel()
	if attachment.LocalPath != "" {
		info, err := os.Stat(attachment.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("本地文件已不在（%s）：%w", attachment.LocalPath, err)
		}
		if info.Size() > maxImagePreviewBytes {
			return nil, fmt.Errorf("图片超过 %d MB，已跳过预览", maxImagePreviewBytes>>20)
		}
		return os.ReadFile(attachment.LocalPath)
	}
	data, err := s.clientForAttachment(attachment).DownloadInboundFile(ctx, attachment.Media, attachment.FileSize)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxImagePreviewBytes {
		return nil, fmt.Errorf("图片超过 %d MB，已跳过预览", maxImagePreviewBytes>>20)
	}
	return data, nil
}

// OpenInboundFile 下载入站附件到受管目录并用系统关联程序打开（幂等复用已落盘副本）。
func (s *Service) OpenInboundFile(attachmentID string) (string, error) {
	attachment, ok := s.attachments.get(strings.TrimSpace(attachmentID))
	if !ok {
		return "", fmt.Errorf("附件不存在或已过期")
	}
	if path, ok := s.attachments.openedPath(attachmentID); ok {
		if s.OpenFile == nil {
			return path, fmt.Errorf("打开能力未接线（文件已在 %s）", path)
		}
		if err := s.OpenFile(path); err != nil {
			return path, fmt.Errorf("文件已下载到 %s，但打开失败: %w", path, err)
		}
		return path, nil
	}
	ctx, cancel := attachmentTimeout()
	defer cancel()
	if attachment.LocalPath != "" {
		if _, err := os.Stat(attachment.LocalPath); err != nil {
			return "", fmt.Errorf("本地文件已不在（%s）：%w", attachment.LocalPath, err)
		}
		if s.OpenFile == nil {
			return attachment.LocalPath, fmt.Errorf("打开能力未接线")
		}
		if err := s.OpenFile(attachment.LocalPath); err != nil {
			return attachment.LocalPath, fmt.Errorf("打开失败: %w", err)
		}
		return attachment.LocalPath, nil
	}
	data, err := s.clientForAttachment(attachment).DownloadInboundFile(ctx, attachment.Media, attachment.FileSize)
	if err != nil {
		return "", err
	}
	target, err := s.attachments.stageOpenedFile(attachmentID, attachment.FileName, data)
	if err != nil {
		return "", err
	}
	if s.OpenFile == nil {
		return target, fmt.Errorf("打开能力未接线（文件已下载到 %s）", target)
	}
	if err := s.OpenFile(target); err != nil {
		return target, fmt.Errorf("文件已下载到 %s，但打开失败: %w", target, err)
	}
	return target, nil
}

// SaveInboundFile 下载入站附件并存到"下载"目录（同名不覆盖，自动加序号）。
func (s *Service) SaveInboundFile(attachmentID string) (string, error) {
	attachment, ok := s.attachments.get(strings.TrimSpace(attachmentID))
	if !ok {
		return "", fmt.Errorf("附件不存在或已过期")
	}
	dir := ""
	if s.DownloadsDir != nil {
		dir = s.DownloadsDir()
	}
	if dir == "" {
		return "", fmt.Errorf("找不到「下载」目录")
	}
	ctx, cancel := attachmentTimeout()
	defer cancel()
	var data []byte
	var err error
	if attachment.LocalPath != "" {
		info, statErr := os.Stat(attachment.LocalPath)
		if statErr != nil {
			return "", fmt.Errorf("本地文件已不在（%s）：%w", attachment.LocalPath, statErr)
		}
		if info.Size() > maxInboundAttachmentSize {
			return "", fmt.Errorf("文件超过大小限制")
		}
		data, err = os.ReadFile(attachment.LocalPath)
	} else {
		data, err = s.clientForAttachment(attachment).DownloadInboundFile(ctx, attachment.Media, attachment.FileSize)
	}
	if err != nil {
		return "", err
	}
	target := uniqueBelow(dir, attachment.FileName)
	if err := writeFileAtomically(target, data); err != nil {
		return "", err
	}
	return target, nil
}

// RevealAttachment 在资源管理器定位已落盘的受管副本；本机发出的附件定位源文件。
func (s *Service) RevealAttachment(attachmentID string) error {
	if att, ok := s.attachments.get(strings.TrimSpace(attachmentID)); ok && att.LocalPath != "" {
		if s.RevealFile == nil {
			return fmt.Errorf("定位能力未接线")
		}
		if _, err := os.Stat(att.LocalPath); err != nil {
			return fmt.Errorf("本地文件已不在：%s", att.LocalPath)
		}
		return s.RevealFile(att.LocalPath)
	}
	path, ok := s.attachments.openedPath(strings.TrimSpace(attachmentID))
	if !ok {
		return fmt.Errorf("该附件还没有本地副本")
	}
	if s.RevealFile == nil {
		return fmt.Errorf("定位能力未接线")
	}
	return s.RevealFile(path)
}

func (s *Service) clientForAttachment(attachment inboundAttachment) *Client {
	if acc, ok := s.store.AccountByID(attachment.AccountID); ok {
		return s.getClientForAccount(acc.BaseURL)
	}
	return s.defaultClient
}

// uniqueBelow 在 dir 下为 name 找一个未被占用的落点（"名 (2).ext"式序号）。
func uniqueBelow(dir, name string) string {
	base := sanitizeInboundFileName(name)
	target := filepath.Join(dir, base)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			return target
		}
		target = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
}
