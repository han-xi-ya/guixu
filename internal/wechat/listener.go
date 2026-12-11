package wechat

// listener.go 账号级长轮询监听：getupdates 拉消息、提取/持久化 context_token、
// 注册入站附件、把消息投给回调（界面经装配层挂 Invalidate，替代旧版事件总线）。
//
// 与旧实现的口径差：
//   - 凭据账走本包 Store（不再依赖外部设置库）；
//   - 通知/事件改为 OnMessage/OnToken 回调，未接线也照常工作（消息进有界缓冲）。

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

type updatesReq struct {
	BotToken             string   `json:"bot_token"`
	LongPollingTimeoutMs int      `json:"longpolling_timeout_ms"`
	BaseInfo             BaseInfo `json:"base_info"`
	GetUpdatesBuf        string   `json:"get_updates_buf"`
}

type updatesResp struct {
	GetUpdatesBuf string          `json:"get_updates_buf"`
	Msgs          []InboundRawMsg `json:"msgs"`
	Ret           int             `json:"ret"`
	ErrMsg        string          `json:"errmsg"`
}

// msgBufMax 界面未消费期间的消息留存上限，超出丢最旧。
const msgBufMax = 100

const (
	manualPollTimeoutMs = 25000 // 给腾讯长轮询留出足够响应时间 (25s)
	loopPollTimeoutMs   = 35000
	pollRetryDelay      = 2 * time.Second
)

// Listener 负责长轮询获取微信消息并提取/刷新 ContextToken。
type Listener struct {
	accountID   string
	client      *Client
	store       *Store
	attachments *attachmentStore
	// OnMessage/OnToken 是出站回调（装配层注入；在轮询 goroutine 上被调，
	// 实现方要做线程收敛——界面侧走 Invalidator.Post）。
	OnMessage  func(InboundMessage)
	OnToken    func(accountID, token, updatedAt, fromUser string)
	cancel     context.CancelFunc
	running    atomic.Bool
	mu         sync.Mutex
	updatesBuf string
	msgBuf     []InboundMessage // 有界缓冲，供界面重新挂载时补取
}

// NewListener 创建账号级监听器（不启动轮询；goroutine 由 Start 派生、Stop 经 cancel 终止）。
func NewListener(accountID string, client *Client, store *Store, attachments *attachmentStore) *Listener {
	return &Listener{accountID: accountID, client: client, store: store, attachments: attachments}
}

// IsRunning 无锁读原子标志，仅表示轮询 goroutine 存活，不代表本轮已成功拉取。
func (l *Listener) IsRunning() bool { return l.running.Load() }

// Start 启动后台长轮询监听。
func (l *Listener) Start() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running.Load() {
		return nil
	}
	acc, ok := l.store.AccountByID(l.accountID)
	if !ok || acc.BotToken == "" {
		return fmt.Errorf("请先完成微信扫码登录")
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.running.Store(true)
	go l.pollLoop(ctx, acc.BotToken)
	return nil
}

// Stop 停止监听。
func (l *Listener) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.running.Load() {
		return
	}
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.running.Store(false)
}

// FetchUpdatesOnce 单次拉取 updates（可用于手动一键刷新 context_token）。
func (l *Listener) FetchUpdatesOnce(ctx context.Context, botToken string) (string, error) {
	if botToken == "" {
		return "", fmt.Errorf("bot_token 不能为空")
	}
	l.mu.Lock()
	buf := l.updatesBuf
	l.mu.Unlock()

	req := updatesReq{
		BotToken:             botToken,
		LongPollingTimeoutMs: manualPollTimeoutMs,
		BaseInfo:             defaultBaseInfo(),
		GetUpdatesBuf:        buf,
	}
	var resp updatesResp
	if err := l.client.post(ctx, "/ilink/bot/getupdates", botToken, req, &resp); err != nil {
		return "", err
	}
	if resp.Ret != 0 && resp.Ret != 200 {
		return "", fmt.Errorf("getupdates failed: ret=%d, msg=%s", resp.Ret, resp.ErrMsg)
	}
	return l.handleUpdates(botToken, resp), nil
}

// handleUpdates 统一处理一轮 getupdates 回执：推进游标、逐条持久化 context_token
// 并派发消息（手动刷新与后台轮询共用同一份语义，两条路径不许各修一半）。
func (l *Listener) handleUpdates(botToken string, resp updatesResp) string {
	if resp.GetUpdatesBuf != "" {
		l.mu.Lock()
		l.updatesBuf = resp.GetUpdatesBuf
		l.mu.Unlock()
	}

	var latestToken string
	now := nowStr()
	for _, msg := range resp.Msgs {
		if msg.ContextToken != "" {
			latestToken = msg.ContextToken
			l.persistContextToken(msg, now)
			if l.OnToken != nil {
				l.OnToken(l.accountID, latestToken, now, msg.FromUserID)
			}
		}
		l.dispatchInboundMsg(msg, now)
	}
	return latestToken
}

// persistContextToken 把消息携带的 context_token（及首次见到的对端 ID）落账。
func (l *Listener) persistContextToken(msg InboundRawMsg, now string) {
	token := msg.ContextToken
	if err := l.store.Update(func(list *[]Account) error {
		for i := range *list {
			if (*list)[i].ID == l.accountID {
				(*list)[i].ContextToken = token
				(*list)[i].ContextTokenUpdatedAt = now
				if msg.FromUserID != "" && (*list)[i].TargetUserID == "" {
					(*list)[i].TargetUserID = msg.FromUserID
				}
				break
			}
		}
		return nil
	}); err != nil {
		slog.Warn("failed to persist updated wechat context_token", "err", err, "accountId", l.accountID)
	}
}

func (l *Listener) pollLoop(ctx context.Context, botToken string) {
	slog.Info("wechat listener started", "accountId", l.accountID)
	defer func() {
		l.running.Store(false)
		slog.Info("wechat listener stopped", "accountId", l.accountID)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		l.mu.Lock()
		buf := l.updatesBuf
		l.mu.Unlock()

		req := updatesReq{
			BotToken:             botToken,
			LongPollingTimeoutMs: loopPollTimeoutMs,
			BaseInfo:             defaultBaseInfo(),
			GetUpdatesBuf:        buf,
		}
		var resp updatesResp
		if err := l.client.post(ctx, "/ilink/bot/getupdates", botToken, req, &resp); err != nil {
			if ctx.Err() != nil {
				return
			}
			if !waitBackoff(ctx, pollRetryDelay) {
				return
			}
			continue
		}
		if resp.Ret != 0 && resp.Ret != 200 {
			if !waitBackoff(ctx, pollRetryDelay) {
				return
			}
			continue
		}
		l.handleUpdates(botToken, resp)
	}
}

// waitBackoff 可被 ctx 打断的退避等待：硬 Sleep 会让 Stop() 之后还空转到退避结束。
func waitBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (l *Listener) dispatchInboundMsg(msg InboundRawMsg, now string) {
	for _, item := range msg.ItemList {
		inMsg := InboundMessage{
			AccountID: l.accountID,
			From:      msg.FromUserID,
			Type:      item.Type,
			Time:      now,
		}
		if item.TextItem != nil {
			inMsg.Text = item.TextItem.Text
		}
		if item.ImageItem != nil {
			fileName := inboundImageFileName(time.Now())
			if l.attachments == nil {
				inMsg.AttachmentError = "附件服务未初始化"
			} else if id, err := l.attachments.registerImage(l.accountID, fileName, item.ImageItem.Media); err != nil {
				inMsg.AttachmentError = err.Error()
				slog.Warn("wechat inbound image is not downloadable",
					"accountId", l.accountID, "err", err)
			} else {
				inMsg.FileName = fileName
				inMsg.AttachmentID = id
				inMsg.Downloadable = true
			}
		}
		if item.FileItem != nil {
			inMsg.FileName = sanitizeInboundFileName(item.FileItem.FileName)
			inMsg.FileSize = int64(item.FileItem.Len)
			if l.attachments == nil {
				inMsg.AttachmentError = "附件服务未初始化"
			} else if id, err := l.attachments.register(l.accountID, *item.FileItem); err != nil {
				inMsg.AttachmentError = err.Error()
				slog.Warn("wechat inbound file is not downloadable",
					"accountId", l.accountID, "fileName", inMsg.FileName, "err", err)
			} else {
				inMsg.AttachmentID = id
				inMsg.Downloadable = true
			}
		}

		l.mu.Lock()
		l.msgBuf = append(l.msgBuf, inMsg)
		if len(l.msgBuf) > msgBufMax {
			l.msgBuf = l.msgBuf[len(l.msgBuf)-msgBufMax:]
		}
		l.mu.Unlock()

		if l.OnMessage != nil {
			l.OnMessage(inMsg)
		}
	}
}

// DrainMsgBuf 取走缓冲区中所有消息（消费后清空）。
func (l *Listener) DrainMsgBuf() []InboundMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.msgBuf) == 0 {
		return nil
	}
	out := l.msgBuf
	l.msgBuf = nil
	return out
}
