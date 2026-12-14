package main

import (
	"errors"
	"testing"
	"time"

	"guixu/internal/spec"
	"guixu/internal/ui"
)

func TestBuildTrayMenu(t *testing.T) {
	entries := []ui.TrayEntry{
		{Label: "AirSnip", Feature: "airsnip"},
		{Label: "notepad", Path: `C:\Windows\System32\notepad.exe`},
	}
	launched := make(chan ui.TrayEntry, 2)
	notes := make(chan string, 1)
	restored, quit := 0, 0
	items := buildTrayMenu(entries, func() { restored++ }, func() { quit++ },
		func(e ui.TrayEntry) error {
			if e.Label == "notepad" {
				return errors.New("文件不存在")
			}
			launched <- e
			return nil
		}, func(msg string) { notes <- msg })

	// 结构：恢复 / 分隔 / 两条自定义 / 分隔 / 退出。
	if len(items) != 6 {
		t.Fatalf("菜单 %d 项，期望 6", len(items))
	}
	if !items[1].Separator || !items[4].Separator {
		t.Fatal("两条分隔线必须在位")
	}
	if items[2].Title != "AirSnip" || items[3].Title != "notepad" {
		t.Fatalf("条目顺序错：%s %s", items[2].Title, items[3].Title)
	}
	seen := map[string]bool{}
	for _, it := range items {
		if it.ID != "" {
			if seen[it.ID] {
				t.Fatalf("ID 重复：%s", it.ID)
			}
			seen[it.ID] = true
		}
	}
	items[0].OnSelect()
	if restored != 1 {
		t.Fatal("恢复窗口没接到")
	}
	items[5].OnSelect()
	if quit != 1 {
		t.Fatal("退出没接到")
	}
	items[2].OnSelect()
	select {
	case e := <-launched:
		if e.Feature != "airsnip" {
			t.Fatalf("启动错对象：%+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("启动没发生")
	}
	items[3].OnSelect()
	select {
	case msg := <-notes:
		if msg == "" {
			t.Fatal("失败话术为空")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("失败没回话术")
	}
}

func TestTrayTitlesCarryGlyphs(t *testing.T) {
	entries := ui.DefaultTrayEntries()
	items := buildTrayMenu(entries, func() {}, func() {}, func(ui.TrayEntry) error { return nil }, func(string) {})
	if len(items) != len(entries)+4 {
		t.Fatalf("菜单条数：%d", len(items))
	}
	want := map[string]string{
		spec.FeaturePublicIP:  "🌐 IP 查看",
		spec.FeatureWiFi:      "📶 Wi-Fi 密码",
		spec.FeatureSpeedtest: "⏱ 测网速",
		spec.FeatureWechat:    "💬 微信 ClawBot",
		spec.FeatureFileshare: "🔄 局域网快传",
		spec.FeatureSysInfo:   "🖥 电脑系统信息",
	}
	got := map[string]bool{}
	for _, it := range items {
		got[it.Title] = true
	}
	for _, title := range want {
		if !got[title] {
			t.Fatalf("缺带图标标题 %q", title)
		}
	}
}
