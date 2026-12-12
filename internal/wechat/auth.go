package wechat

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type qrCodeResp struct {
	QRCode           string `json:"qrcode"`
	QRCodeImgContent string `json:"qrcode_img_content"`
	Ret              int    `json:"ret"`
	ErrMsg           string `json:"errmsg"`
}

type qrStatusResp struct {
	Status       string `json:"status"`
	BotToken     string `json:"bot_token"`
	IlinkBotID   string `json:"ilink_bot_id"`
	IlinkUserID  string `json:"ilink_user_id"`
	BaseURL      string `json:"baseurl"`
	RedirectHost string `json:"redirect_host"`
	Ret          int    `json:"ret"`
	ErrMsg       string `json:"errmsg"`
}

// FetchLoginQRCode 获取微信登录二维码
func (c *Client) FetchLoginQRCode(ctx context.Context) (*QRInfo, error) {
	reqBody := map[string]any{
		"local_token_list": []string{},
	}
	var resp qrCodeResp
	err := c.post(ctx, "/ilink/bot/get_bot_qrcode?bot_type=3", "", reqBody, &resp)
	if err != nil {
		return nil, err
	}
	if resp.Ret != 0 && resp.Ret != 200 {
		return nil, fmt.Errorf("fetch qrcode failed: ret=%d, msg=%s", resp.Ret, resp.ErrMsg)
	}
	if resp.QRCode == "" {
		return nil, fmt.Errorf("empty qrcode returned by server")
	}

	return &QRInfo{
		QRCode:    resp.QRCode,
		QRCodeURL: resp.QRCodeImgContent,
	}, nil
}

// PollQRStatusOn 查询指定二维码的当前状态（单次长轮询，推荐超时 35s）。
// base 空则用客户端默认端点；服务端回 scaned_but_redirect 时后续轮询须把 base
// 换成 redirect_host（官方协议：IDC 重定向）——主机名或完整 URL 皆可。
func (c *Client) PollQRStatusOn(ctx context.Context, base, qrcode string) (*QRStatus, error) {
	endpoint := fmt.Sprintf("/ilink/bot/get_qrcode_status?qrcode=%s", url.QueryEscape(qrcode))
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	switch {
	case strings.HasPrefix(base, "https://") || strings.HasPrefix(base, "http://"):
		endpoint = base + endpoint
	case base != "":
		endpoint = "https://" + base + endpoint
	}

	// 单次请求设置 35 秒超时
	pollCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	var resp qrStatusResp
	err := c.get(pollCtx, endpoint, "", &resp)
	if err != nil {
		return nil, err
	}
	// 业务码非零且服务端没给出可用状态词：如实带 ret/errmsg 报错，不许当成 wait 吞掉。
	// 若状态词仍在（部分回包 ret 与 status 共存），以 status 为准，errmsg 随 Message 透传。
	if resp.Ret != 0 && resp.Ret != 200 && resp.Status == "" {
		return nil, fmt.Errorf("query qrcode status failed: ret=%d, msg=%s", resp.Ret, resp.ErrMsg)
	}

	return &QRStatus{
		Status:       resp.Status,
		BotToken:     resp.BotToken,
		IlinkBotID:   resp.IlinkBotID,
		IlinkUserID:  resp.IlinkUserID,
		BaseURL:      resp.BaseURL,
		RedirectHost: resp.RedirectHost,
		Message:      resp.ErrMsg,
	}, nil
}
