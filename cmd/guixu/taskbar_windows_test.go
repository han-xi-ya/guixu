package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/platform/windows/taskbartb"
)

// taskbarFlipStub 只翻内存开关：绝不解压/起真进程改机主任务栏（红线：测试零真实副作用）。
type taskbarFlipStub struct {
	mu      sync.Mutex
	running bool
}

func (s *taskbarFlipStub) Status() taskbartb.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return taskbartb.Status{Running: true, PID: 4242, Instances: 1}
	}
	return taskbartb.Status{}
}

func (s *taskbarFlipStub) Start() (taskbartb.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = true
	return taskbartb.Status{Running: true, PID: 4242, Instances: 1, Note: "已启动（桩）"}, nil
}

func (s *taskbarFlipStub) Stop() (taskbartb.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	return taskbartb.Status{Note: "已确认退出（桩）"}, nil
}

// TestTaskbarBadgeAutoFollowsActions 是机主反馈的回归闸：点启动/停止后，
// 状态彽标必须自己跟上动作后的实测结果，不许闪一下又退回旧侦查值、逼人手点
// “刷新状态”。桩里全程不点刷新钮。
func TestTaskbarBadgeAutoFollowsActions(t *testing.T) {
	inv := new(app.Invalidator)
	stub := &taskbarFlipStub{}
	view := taskbarView(stub, inv)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { view(c) })
	}})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 1000, Height: 700}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	paint := func() string {
		t.Helper()
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		f := d.Snapshot()
		var b strings.Builder
		for _, l := range f.Labels {
			b.WriteString(l.Value)
			b.WriteByte('\n')
		}
		for _, h := range f.Hits {
			b.WriteString(h.Label)
			b.WriteByte('\n')
		}
		return b.String()
	}
	settle := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(paint(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("动作落定后屏上始终没有 %q", want)
			}
			time.Sleep(10 * time.Millisecond)
		}
		// 关键判据：出现后再连画多帧仍须在屏——旧 bug 是落定帧刚显示新状态，
		// 下一帧就被动作前的旧侦查完成值覆盖回去。
		for range 10 {
			if !strings.Contains(paint(), want) {
				t.Fatalf("%q 闪一下又退回：旧侦查值覆盖了动作后的新状态", want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// 进页首探：状态彽标不空挂。
	settle("未运行")
	clickHit(t, d, "启动")
	settle("上次操作：已启动（桩）")
	settle("运行中 · PID 4242")
	clickHit(t, d, "停止")
	settle("上次操作：已确认退出（桩）")
	settle("未运行")
	// 兜底的手动刷新钮仍在（红线：不破坏既有能力）。
	clickHit(t, d, "刷新状态")
	settle("未运行")
}
