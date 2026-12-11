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

// taskbarFlipStub 只翻内存开关与内存配置：绝不解压/起真进程改机主任务栏，
// 也绝不碰真盘 INI（红线：测试零真实副作用）。
type taskbarFlipStub struct {
	mu      sync.Mutex
	running bool
	cfg     taskbartb.Config
	applied []taskbartb.Config // ApplyConfig 收到的配置（表单→后端口径闸）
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

func (s *taskbarFlipStub) ReadConfig() (taskbartb.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, nil
}

func (s *taskbarFlipStub) ApplyConfig(c taskbartb.Config) (taskbartb.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, c)
	s.cfg = c
	st := taskbartb.Status{Running: s.running}
	if s.running {
		st.PID, st.Instances = 4242, 1
		st.Note = "配置已写入，已重启生效（桩）"
	} else {
		st.Note = "配置已写入；当前未在运行，下次启动生效（桩）"
	}
	return st, nil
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

// TestTaskbarConfigFormRoundTrip 钉死配置卡的最小闭环：进页把盘上生效值摆进
// 表单与说明行；点「应用并重启生效」后，后端收到的必须是表单当前口径的配置
// （未手改时=盘上原值），落定文案走平台的如实 Note。桩全程只动内存。
func TestTaskbarConfigFormRoundTrip(t *testing.T) {
	inv := new(app.Invalidator)
	stub := &taskbarFlipStub{cfg: taskbartb.Config{
		Mode: 2, Color: "#112233", Opacity: 40,
		MaximizedMode: -1, MaximizedOpacity: 0, MaximizedOverlap: true,
		AutoReapply: true, RestoreOnExit: true, AutoWhiteText: true,
		TrayMode: -1, TrayOpacity: 0, TrayColor: "#000000",
		TaskbarOverflowFollow: true, PanelOverWindow: 1, Log: true,
	}}
	view := taskbarView(stub, inv)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).Fill().Children(func() { view(c) })
	}})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 1000, Height: 760}), nil, headless.Options{})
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
		var b strings.Builder
		for _, l := range d.Snapshot().Labels {
			b.WriteString(l.Value)
			b.WriteByte('\n')
		}
		return b.String()
	}
	settle := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(paint(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("屏上始终没有 %q", want)
			}
			time.Sleep(10 * time.Millisecond)
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	settle("外观配置")
	settle("盘上生效值：任务栏 亚克力 · 不透明度 40% · 底色 #112233；托盘 不自定义 · 不透明度 0% · 底色 #000000 · 快速设置不跟随")
	clickHit(t, d, "应用并重启生效")
	settle("上次操作：配置已写入；当前未在运行，下次启动生效（桩）")
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.applied) != 1 {
		t.Fatalf("应用没走到后端（%d 次）", len(stub.applied))
	}
	if stub.applied[0].Mode != 2 || stub.applied[0].Opacity != 40 || stub.applied[0].Color != "#112233" {
		t.Fatalf("表单送出去的口径变了：%+v", stub.applied[0])
	}
	// 托盘三件 + 快速设置跟随：未手改也必须原样往返（漏接一条就是回归）。
	if stub.applied[0].TrayMode != -1 || stub.applied[0].TrayOpacity != 0 || stub.applied[0].TrayColor != "#000000" || stub.applied[0].QuickSettingsFollow {
		t.Fatalf("托盘口径没走表单：%+v", stub.applied[0])
	}
}
