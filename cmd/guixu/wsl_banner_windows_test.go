package main

import (
	"context"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func TestWslCrossTabCancellation(t *testing.T) {
	for _, width := range []int{400, 900} {
		ctx, cancel := context.WithCancel(context.Background())
		stage := &wslStageMonitor{cancel: cancel, state: stageSnapshot{title: "克隆：测试实例", phase: "导出 tar 备份", active: true, cancellable: true}}
		inv := new(app.Invalidator)
		page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: wslWorkspace(inv, stage)})
		s, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 720}), nil, headless.Options{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		d := s.Driver()
		click := func(label string) {
			t.Helper()
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
			for _, h := range d.Snapshot().Hits {
				if h.Label == label {
					if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
						t.Fatal(err)
					}
					return
				}
			}
			t.Fatalf("%d: missing %s", width, label)
		}
		// 任务从发行版页起跑，切到别的页仍要能请求取消，且不能提前报告结束。
		ports, distros := "端口", "发行版"
		if width >= 640 {
			ports, distros = "端口转发", "本机发行版"
		}
		click(ports)
		click("请求取消")
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		if ctx.Err() != context.Canceled || !stage.snapshot().active {
			t.Fatal("切页后应能请求取消，但不能提前报告任务结束")
		}
		click(distros)
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, l := range d.Snapshot().Labels {
			if l.Value == "克隆：测试实例" {
				found = true
			}
		}
		if !found {
			t.Fatal("切回原组后任务横幅应仍在")
		}
		s.Close()
		cancel()
	}
}
