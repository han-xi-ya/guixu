package main

// wechat_notify.go 把「微信 ClawBot 入站消息」接到 Windows 托盘气泡：
// 仅在通知开关开启且主窗口在后台（收进托盘/最小化/失去焦点）时提醒。
//
// 监听在独立 goroutine 上跑，读窗口态走 Window 的原子方法，
// 前台态由 preference_window 的 OnActivate/OnDeactivate 写原子量。

import (
	"log/slog"
	"strings"
	"sync/atomic"

	"github.com/vivaui/viva/app"

	wx "guixu/internal/wechat"
)

// windowBackground 记录主窗口引用与前台态，供监听协程判断是否在后台。
type windowBackground struct {
	win    atomic.Pointer[app.Window]
	active atomic.Bool
}

func (b *windowBackground) attach(w *app.Window) { b.win.Store(w) }
func (b *windowBackground) setActive(v bool)     { b.active.Store(v) }

// inBackground 报告主窗口是否不在前台：未开窗/已关窗不算后台（不发）。
func (b *windowBackground) inBackground() bool {
	if b == nil {
		return false
	}
	w := b.win.Load()
	if w == nil || w.Closed() {
		return false
	}
	return w.Hidden() || w.Minimized() || !b.active.Load()
}

// wechatNotifyTitle 用账号备注名做通知标题；没有备注时回落到功能名。
func wechatNotifyTitle(remark string) string {
	remark = strings.TrimSpace(remark)
	if remark == "" {
		return "微信 ClawBot"
	}
	return "微信 ClawBot · " + remark
}

// wechatNotifyPreview 把入站消息压成通知正文（托盘气泡可读长度内）。
func wechatNotifyPreview(m wx.InboundMessage) string {
	var body string
	switch {
	case strings.TrimSpace(m.Text) != "":
		body = strings.TrimSpace(m.Text)
	case m.Type == 2:
		body = "[图片]"
	case m.FileName != "":
		body = "[文件] " + m.FileName
	case m.Type == 3:
		body = "[语音]"
	case m.Type == 5:
		body = "[视频]"
	default:
		body = "[消息]"
	}
	if r := []rune(body); len(r) > 80 {
		body = string(r[:80]) + "…"
	}
	return body
}

// sendWechatNotification 在通知开关开启且窗口在后台时发一条系统气泡；
// 前台或开关关闭时静默跳过。发送失败只记日志，不打断监听。
func sendWechatNotification(svc *wx.Service, enabled bool, bg *windowBackground, m wx.InboundMessage) {
	if !enabled || !bg.inBackground() {
		return
	}
	title := wechatNotifyTitle(svc.RemarkName(m.AccountID))
	body := wechatNotifyPreview(m)
	if err := app.SendNotification(app.Notification{Title: title, Body: body}); err != nil {
		slog.Warn("wechat notification failed", "err", err)
	}
}
