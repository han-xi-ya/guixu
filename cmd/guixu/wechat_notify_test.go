//go:build windows

package main

import (
	"strings"
	"testing"

	wx "guixu/internal/wechat"
)

func TestWechatNotifyPreview(t *testing.T) {
	cases := []struct {
		name string
		msg  wx.InboundMessage
		want string
	}{
		{"文字", wx.InboundMessage{Type: 1, Text: "  3 号机 CPU 过热  "}, "3 号机 CPU 过热"},
		{"图片", wx.InboundMessage{Type: 2, FileName: "微信图片_1.jpg"}, "[图片]"},
		{"文件", wx.InboundMessage{Type: 4, FileName: "月报.pdf"}, "[文件] 月报.pdf"},
		{"语音", wx.InboundMessage{Type: 3}, "[语音]"},
		{"视频", wx.InboundMessage{Type: 5, FileName: "a.mp4"}, "[文件] a.mp4"},
		{"空消息", wx.InboundMessage{Type: 1}, "[消息]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wechatNotifyPreview(tc.msg); got != tc.want {
				t.Errorf("preview=%q 期望 %q", got, tc.want)
			}
		})
	}

	long := strings.Repeat("热", 100)
	got := wechatNotifyPreview(wx.InboundMessage{Type: 1, Text: long})
	if r := []rune(got); len(r) != 81 || !strings.HasSuffix(got, "…") {
		t.Errorf("长正文应截断到 80 字 + 省略号，得长度 %d", len([]rune(got)))
	}
}

func TestWechatNotifyTitle(t *testing.T) {
	if got := wechatNotifyTitle(" 告警通知号 "); got != "微信 ClawBot · 告警通知号" {
		t.Errorf("title=%q", got)
	}
	if got := wechatNotifyTitle("  "); got != "微信 ClawBot" {
		t.Errorf("空备注 title=%q", got)
	}
}

func TestWindowBackgroundNilSafe(t *testing.T) {
	var bg *windowBackground
	if bg.inBackground() {
		t.Fatal("nil tracker 不应判为后台")
	}
	w := new(windowBackground)
	if w.inBackground() {
		t.Fatal("未接窗口前不应判为后台")
	}
}
