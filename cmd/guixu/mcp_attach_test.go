package main

import (
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/spec"
)

// 空数据根 = sculta 没有生效版本落位：接入卡必须如实报"无法接入"，
// 不猜路径、不画客户端行（红线 A2）。常驻判据，非仅导帧。
func TestMCPAttachFailClosed(t *testing.T) {
	t.Setenv("GUIXU_DATA_ROOT", t.TempDir())
	s, ok := spec.Get("sculta")
	if !ok || s.MCP == nil {
		t.Fatal("sculta 没登记或没声明 MCP 位")
	}
	inv := new(app.Invalidator)
	panel := mcpAttachControls(s)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { panel(c) })
	}})
	ss, err := headless.Open(ui.Configure(p, app.Config{Width: 640, Height: 500}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	if err := ss.Expect("text", "无法接入", "within", "5000"); err != nil {
		t.Fatalf("没生效版本却没报无法接入：%v", err)
	}
}
