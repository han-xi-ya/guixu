package wechat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// QRInfo 微信登录二维码信息
type QRInfo struct {
	QRCode    string `json:"qrcode"`
	QRCodeURL string `json:"qrcodeUrl"`
}

// ScanContent 返回应编码进二维码图形的内容：服务端 qrcode_img_content 给的是
// 微信可识别的绑定链接（实测形如 https://liteapp.weixin.qq.com/q/…?qrcode=<token>&bot_type=3，
// 官方协议文档明言"客户端展示 qrcode_img_content"），空则回退 qrcode token。
// 注意：状态轮询用的仍是 QRCode token，不是这里的返回值——画码与轮询是两个字段。
func (q *QRInfo) ScanContent() string {
	if q == nil {
		return ""
	}
	if s := strings.TrimSpace(q.QRCodeURL); s != "" {
		return s
	}
	return q.QRCode
}

// QR 绑定状态词表（get_qrcode_status 实际返回的封闭集合，对照官方协议文档
// Tencent/openclaw-weixin docs/protocol_zh_CN.md 与 login-qr.ts 状态联合类型；
// 真机实测：不存在的 qrcode 回 {"ret":0,"status":"expired"}）。
// 拼写以服务端为准：是 scaned（单词 n），不是 scanned。
const (
	QRStatusWait              = "wait"                // 等待扫码
	QRStatusScaned            = "scaned"              // 已扫码，待手机确认
	QRStatusConfirmed         = "confirmed"           // 确认完成，携带 bot_token 等凭证
	QRStatusExpired           = "expired"             // 二维码过期，须重取
	QRStatusScanedRedirect    = "scaned_but_redirect" // 已扫码但需切换轮询主机（redirect_host）
	QRStatusBindedRedirect    = "binded_redirect"     // 该机器人已绑定过，不再签发新凭证（终态）
	QRStatusVerifyCodeBlocked = "verify_code_blocked" // PIN 连错被锁（须重取码）
)

// qrStatusNeedVerifyCodeMark 是 PIN 询问标记：官方词表中 need_verifycode 与
// confirmed_but_need_verifycode 两种状态都含该子串，含义都是"手机上出了数字要回填"。
// 本客户端从不请求 verify_pin，正常走不到；留作如实识别的防线。
const qrStatusNeedVerifyCodeMark = "need_verifycode"

// QRStatusNeedsVerifyCode 报告该状态是否要求回填手机 PIN（归墟无 PIN 输入面，
// 命中时界面应如实报错并引导重扫，不许静默当 wait 拖到过期）。
func QRStatusNeedsVerifyCode(status string) bool {
	return strings.Contains(status, qrStatusNeedVerifyCodeMark)
}

// QRStatus 登录状态响应（Status 原样透传服务端词表，界面按上表全量分支）。
type QRStatus struct {
	Status       string `json:"status"`
	BotToken     string `json:"botToken,omitempty"`
	IlinkBotID   string `json:"ilinkBotId,omitempty"`
	IlinkUserID  string `json:"ilinkUserId,omitempty"`
	BaseURL      string `json:"baseUrl,omitempty"`
	RedirectHost string `json:"redirectHost,omitempty"` // 仅 scaned_but_redirect 时出现
	Message      string `json:"message,omitempty"`
}

// WechatAccountState 微信单账号运行时状态模型
type WechatAccountState struct {
	ID                    string `json:"id"`
	RemarkName            string `json:"remarkName"`
	BotToken              string `json:"botToken"`
	IlinkBotID            string `json:"ilinkBotId"`
	IlinkUserID           string `json:"ilinkUserId"`
	ContextToken          string `json:"contextToken"`
	ContextTokenUpdatedAt string `json:"contextTokenUpdatedAt"`
	TargetUserID          string `json:"targetUserId"`
	BaseURL               string `json:"baseUrl"`
	CreatedAt             string `json:"createdAt"`
	IsListening           bool   `json:"isListening"`
}

// WechatState 模块当前运行时状态（兼容旧版接口）
type WechatState struct {
	IsLoggedIn            bool                 `json:"isLoggedIn"`
	BotToken              string               `json:"botToken"`
	IlinkBotID            string               `json:"ilinkBotId"`
	IlinkUserID           string               `json:"ilinkUserId"`
	ContextToken          string               `json:"contextToken"`
	ContextTokenUpdatedAt string               `json:"contextTokenUpdatedAt"`
	TargetUserID          string               `json:"targetUserId"`
	IsListening           bool                 `json:"isListening"`
	Accounts              []WechatAccountState `json:"accounts"`
}

// SendMessageReq 发送消息请求
type SendMessageReq struct {
	AccountID string `json:"accountId,omitempty"`
	ToUserID  string `json:"toUserId"`
	Content   string `json:"content"`
	FilePath  string `json:"filePath,omitempty"`
}

// AttachmentActionResult 文件选择/保存对话框的回执： canceled=true 表示用户取消（Path 为空）；
// 另存成功时 Path 为落盘绝对路径。
type AttachmentActionResult struct {
	Path     string `json:"path,omitempty"`
	Canceled bool   `json:"canceled,omitempty"`
}

// OutgoingAttachmentDraft 是发送前预览所需的安全元数据；Path 仅供本地 Wails 窗口回传确认发送。
type OutgoingAttachmentDraft struct {
	Path       string `json:"path"`
	FileName   string `json:"fileName"`
	FileSize   int64  `json:"fileSize"`
	IsImage    bool   `json:"isImage"`
	PreviewURL string `json:"previewUrl,omitempty"`
	Temporary  bool   `json:"temporary,omitempty"`
}

// InboundMessage 接收到的消息（业务实体）
type InboundMessage struct {
	AccountID       string `json:"accountId"`
	From            string `json:"from"`
	Type            int    `json:"type"` // 1: Text, 2: Image, 3: Voice, 4: File, 5: Video
	Text            string `json:"text,omitempty"`
	MediaPath       string `json:"mediaPath,omitempty"`
	FileName        string `json:"fileName,omitempty"`
	FileSize        int64  `json:"fileSize,omitempty"`
	AttachmentID    string `json:"attachmentId,omitempty"`
	Downloadable    bool   `json:"downloadable,omitempty"`
	AttachmentError string `json:"attachmentError,omitempty"`
	Time            string `json:"time"`
}

// InboundTextPayload 文本消息载荷
type InboundTextPayload struct {
	Text string `json:"text"`
}

// InboundMediaPayload 媒体资源载荷
type InboundMediaPayload struct {
	Media InboundMedia `json:"media"`
}

// InboundMedia 微信媒体下载凭据（仅后端使用，不透传前端）
type InboundMedia struct {
	EncryptQueryParam string `json:"encrypt_query_param"`
	AESKey            string `json:"aes_key"`
	EncryptType       int    `json:"encrypt_type"`
}

// InboundFileSize 兼容微信将文件长度编码为 JSON 字符串或整数。
type InboundFileSize int64

// UnmarshalJSON 同时接受 JSON 字符串与整数两种形态；空/null 归零，负数拒绝。
func (s *InboundFileSize) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*s = 0
		return nil
	}

	var text string
	if data[0] == '"' {
		if err := json.Unmarshal(data, &text); err != nil {
			return fmt.Errorf("parse file size string: %w", err)
		}
	} else {
		text = string(data)
	}

	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 {
		return fmt.Errorf("invalid file size %q", text)
	}
	*s = InboundFileSize(value)
	return nil
}

// InboundFilePayload 文件消息载荷
type InboundFilePayload struct {
	Media    InboundMedia    `json:"media"`
	FileName string          `json:"file_name"`
	Len      InboundFileSize `json:"len"`
}

// InboundRawItem 原始单条消息元素
type InboundRawItem struct {
	Type      int                  `json:"type"`
	TextItem  *InboundTextPayload  `json:"text_item,omitempty"`
	ImageItem *InboundMediaPayload `json:"image_item,omitempty"`
	FileItem  *InboundFilePayload  `json:"file_item,omitempty"`
}

// InboundRawMsg 原始消息外层结构
type InboundRawMsg struct {
	FromUserID   string           `json:"from_user_id"`
	ToUserID     string           `json:"to_user_id"`
	ContextToken string           `json:"context_token"`
	ItemList     []InboundRawItem `json:"item_list"`
}
