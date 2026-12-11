package main

import (
	"context"
	"guixu/internal/platform/windows/wifiprofiles"
	toolui "guixu/internal/ui"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func fixtureLANLinks() ([]lanLink, error) {
	return []lanLink{{name: "演示网卡", local: netip.MustParseAddr("192.168.50.2"), subnet: netip.MustParsePrefix("192.168.50.0/24")}}, nil
}

func fixtureIPAdapters() ([]ipAdapter, error) {
	return []ipAdapter{{name: "演示网卡", addresses: []string{"192.168.50.2"}, gateways: []string{"192.168.50.1"}, dns: []string{"192.168.50.53"}}}, nil
}

func TestNetworkReviewFrames(t *testing.T) {
	for _, name := range []string{"network", "lan", "ip", "wifi"} {
		variants := []string{"wide", "narrow"}
		if name == "network" || name == "lan" {
			variants = append(variants, "dark-wide", "dark-narrow")
		}
		for _, variant := range variants {
			t.Run(name+"/"+variant, func(t *testing.T) {
				size := strings.TrimPrefix(variant, "dark-")
				inv := new(app.Invalidator)
				posts := make(chan func(), 1)
				ctx, leave := context.WithCancel(context.Background())
				defer leave()
				var clipboard string
				connectedKey := "example-only"
				var view func(ui.C)
				var expected []string
				switch name {
				case "network":
					view = newNetworkView(inv)
					expected = []string{"TCP 连通性", "目标主机", "测试连通性"}
				case "lan":
					view = lanView(inv, fixtureLANLinks)
					expected = []string{"演示网卡", "开始发现", "选择网卡并开始发现后"}
				case "ip":
					view = ipView(inv, fixtureIPAdapters, func(_ context.Context, v4 bool) (string, error) {
						if v4 {
							return "192.0.2.1", nil
						}
						return "2001:db8::1", nil
					})
					expected = []string{"演示网卡", "网关：192.168.50.1", "DNS：192.168.50.53", "IPv4：192.0.2.1", "IPv6：2001:db8::1"}
				case "wifi":
					view = wifiView(ctx, func() ([]wifiprofiles.Network, error) {
						return []wifiprofiles.Network{{Name: "演示无线网络 A", Adapter: "无线网卡", Connected: true}, {Name: "演示无线网络 B", Adapter: "无线网卡"}}, nil
					}, func(n wifiprofiles.Network) (wifiprofiles.Share, error) {
						pw := connectedKey
						if !n.Connected {
							pw = "saved-example"
						}
						return wifiprofiles.Share{SSID: n.Name, Security: "WPA", Password: pw}, nil
					}, func(s string) error { clipboard = s; return nil }, func(fn func()) { posts <- fn })
					expected = []string{"已保存的 Wi-Fi 网络", "密码：example-only", "当前连接", "密码：saved-example", "演示无线网络 A", "演示无线网络 B", "复制密码", "手机扫码"}
					if size == "wide" {
						expected = append(expected, "网络名称 (SSID)", "操作")
					}
				}
				shell := toolui.NewShell()
				mode := toolui.ThemeLight
				if variant != size {
					mode = toolui.ThemeDark
				}
				shell.SetThemeChoice(mode)
				palette := shell.Palette()
				page := ui.NewPage(ui.PageConfig{Invalidator: inv, Theme: &palette, View: func(c ui.C) {
					ui.Column(c).Fill().Pad(16).Background(c.Theme().Background).Children(func() { view(c) })
				}})
				config := app.Config{Width: 900, Height: 720}
				if size == "narrow" {
					config.Width = 400
				}
				s, err := headless.Open(ui.Configure(page, config), nil, headless.Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				d := s.Driver()
				frame := func() string {
					t.Helper()
					if err := d.Paint(); err != nil {
						t.Fatal(err)
					}
					f := d.Snapshot()
					var words []string
					for _, l := range f.Labels {
						words = append(words, l.Value)
					}
					for _, h := range f.Hits {
						words = append(words, h.Label)
					}
					return strings.Join(words, "\n")
				}
				save := func(suffix string) {
					if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
						if variant != size {
							suffix += "-dark"
						}
						if size == "narrow" {
							suffix += "-narrow"
						}
						if err := s.Screenshot(filepath.Join(dir, name+suffix+".png")); err != nil {
							t.Fatal(err)
						}
					}
				}
				deadline := time.Now().Add(2 * time.Second)
				for {
					select {
					case fn := <-posts:
						fn()
					default:
					}
					words := frame()
					missing := ""
					for _, key := range expected {
						if !strings.Contains(words, key) {
							missing = key
							break
						}
					}
					if missing == "" {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("缺少 %s：%s", missing, words)
					}
					time.Sleep(time.Millisecond)
				}
				if name == "network" || name == "lan" {
					primary := "测试连通性"
					if name == "lan" {
						primary = "开始发现"
					}
					visible := false
					for _, h := range d.Snapshot().Hits {
						if h.Label != primary {
							continue
						}
						b := h.Bounds
						visible = b.Width > 0 && b.Height > 0 && b.X >= 0 && b.Y >= 0 &&
							b.X+b.Width <= float32(config.Width) && b.Y+b.Height <= float32(config.Height)
						if visible {
							break
						}
					}
					if !visible {
						t.Fatalf("主要操作 %q 不在可见区域", primary)
					}
				}
				save("")
				click := func(label string) {
					t.Helper()
					for _, h := range d.Snapshot().Hits {
						if h.Label == label {
							if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
								t.Fatal(err)
							}
							return
						}
					}
					t.Fatalf("找不到按钮 %s", label)
				}
				if name == "wifi" {
					if strings.Contains(frame(), "查看密码") {
						t.Fatal("仍显示独立的查看按钮")
					}
					if strings.Contains(frame(), "点网络名称显示") {
						t.Fatal("密码仍需点击名称才显示")
					}
					got := frame()
					if !strings.Contains(got, "密码：example-only") || !strings.Contains(got, "密码：saved-example") {
						t.Fatal("已保存网络密码未直接显示")
					}
					click("手机扫码")
					const qrTitle = "扫码连接：演示无线网络 A"
					if got = frame(); !strings.Contains(got, qrTitle) {
						t.Fatal(got)
					}
					save("-qr")
					click("关闭二维码")
					if after := frame(); strings.Contains(after, qrTitle) {
						t.Fatal("二维码未关闭")
					}
					click("复制密码")
					frame()
					select {
					case fn := <-posts:
						fn()
					case <-time.After(time.Second):
						t.Fatal("复制操作未完成")
					}
					if !strings.Contains(frame(), "密码已复制到系统剪贴板") || clipboard != "example-only" {
						t.Fatal("复制未返回当前展示的密码")
					}
					click("复制密码")
					frame()
					select {
					case apply := <-posts:
						leave()
						clipboard = "新的剪贴板内容"
						apply()
						if clipboard != "新的剪贴板内容" {
							t.Fatal("离页后仍覆盖剪贴板")
						}
					case <-time.After(time.Second):
						t.Fatal("复制回调未到达")
					}
				}
				for _, step := range []struct{ page, button, expected, suffix string }{
					{"network", "代理连通性", "SOCKS5", "-proxy"},
					{"ip", "Ping 连通性", "次数", "-ping"},
					{"ip", "路由追踪", "最大跳数", "-trace"},
				} {
					if step.page == name {
						click(step.button)
						if got := frame(); !strings.Contains(got, step.expected) {
							t.Fatalf("点击 %s 后缺少 %s：%s", step.button, step.expected, got)
						}
						save(step.suffix)
					}
				}
			})
		}
	}
}
