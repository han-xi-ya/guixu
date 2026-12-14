package main

import (
	"testing"

	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

func TestTrayPopupItems(t *testing.T) {
	entries := []gx.TrayEntry{
		{Label: "测网速", Feature: spec.FeatureSpeedtest},
		{Label: "notepad", Path: `C:\Windows\System32\notepad.exe`},
	}
	items := trayPopupItems(entries)
	if len(items) != 6 {
		t.Fatalf("条数：%d", len(items))
	}
	if items[0].id != trayIDRestore || items[0].title != "恢复窗口" || items[1].sep == false {
		t.Fatalf("头部不对：%+v", items[:2])
	}
	if items[2].title != "测网速" || items[2].entry == nil || items[2].id != 2 {
		t.Fatalf("条目一不对：%+v", items[2])
	}
	if items[3].entry.Path == "" || items[3].id != 3 {
		t.Fatalf("条目二不对：%+v", items[3])
	}
	if !items[4].sep || items[5].id != trayIDQuit {
		t.Fatalf("尾部不对：%+v", items[4:])
	}
}

// 位图冒烟：现成 logo 能缩成菜单位图；未知 id 与不存在的 EXE 返回 0 不 panic。
func TestTrayBitmaps(t *testing.T) {
	if hb := logoMenuBitmap(spec.FeatureSpeedtest, 16); hb == 0 {
		t.Fatal("speedtest logo 位图生成失败")
	} else {
		pDeleteObj.Call(hb)
	}
	if hb := logoMenuBitmap("no-such-app", 16); hb != 0 {
		t.Fatal("未知 id 不该有位图")
	}
	if hb := exeMenuBitmap(`C:\no-such-file-9f3.exe`, 16); hb != 0 {
		t.Fatal("坏路径不该有位图")
	}
	if hb := exeMenuBitmap(`C:\Windows\System32\notepad.exe`, 16); hb == 0 {
		t.Fatal("notepad 图标位图生成失败")
	} else {
		pDeleteObj.Call(hb)
	}
}
