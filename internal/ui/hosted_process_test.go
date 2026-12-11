package ui

import (
	"errors"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"testing"

	"guixu/internal/ledger"
)

func TestHostedProcessConfirmationVisual(t *testing.T) {
	var finish func(error)
	calls := 0
	p := ProcessPanel{Load: func(deliver func(ProcessView, error)) {
		calls++
		deliver(ProcessView{Active: "1.2", Rows: []ProcessRow{
			{Label: "外部 · 未知 · PID 20"},
			{Label: "本地 · 1.2 · PID 21", Stop: func(force bool, done func(error)) {
				if !force {
					t.Fatal("错误退出方式")
				}
				finish = done
			}},
		}}, nil)
	}}
	d := visualDriver(t, NewShell(), func(c ui.C) { ui.Column(c).Fill().Children(func() { p.View(c) }) })
	if err := d.Resize(1000, 700); err != nil {
		t.Fatal(err)
	}
	click := func(s string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, s)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	visualLabel(t, visualFrame(t, d), "外部 · 未知 · PID 20")
	click("强制结束")
	click("取消")
	if finish != nil {
		t.Fatal("取消仍执行")
	}
	click("强制结束")
	click("确认强制结束")
	if finish == nil {
		t.Fatal("确认未执行")
	}
	finish(errors.New("目标实例已变化"))
	visualLabel(t, visualFrame(t, d), "强制结束失败：目标实例已变化")
	if calls != 2 {
		t.Fatalf("刷新次数 %d", calls)
	}
}

func TestHostedProcessReloadDiscardsOldRead(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	var loads []func(ProcessView, error)
	m.SetProcessLoader(func(_ string, done func(ProcessView, error)) { loads = append(loads, done) })
	d := visualDriver(t, NewShell(), func(c ui.C) { ui.Column(c).Fill().Children(func() { m.processPanel(c, "airsnip") }) })
	frame := func() { visualFrame(t, d) }
	frame()
	if len(loads) != 1 {
		t.Fatal("首次加载次数", len(loads))
	}
	m.RefreshHosted("airsnip")
	frame()
	if len(loads) != 2 {
		t.Fatal("重新安装后未重新探测")
	}
	loads[1](ProcessView{StartBlocked: "没有生效版本"}, nil)
	loads[0](ProcessView{Start: func(func(error)) { t.Fatal("旧的启动操作仍可执行") }}, nil)
	visualLabel(t, visualFrame(t, d), "无法启动：没有生效版本")
	m.SetRemoteLoader(func(string, func(RemoteVersions)) {})
	install := visualHit(t, visualFrame(t, d), gfx.RoleButton, "启动当前版")
	if err := d.Click(install.Bounds.X+install.Bounds.Width/2, install.Bounds.Y+install.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	frame()
	if m.hostedTab != managedVersions || len(loads) != 2 {
		t.Fatal("未安装时应直接进入版本管理")
	}
	m.hostedTab = ""
	m.RefreshHosted("airsnip")
	frame()
	if len(loads) != 3 {
		t.Fatal("选择版本后未重新探测")
	}
	started := false
	loads[2](ProcessView{Active: "2.0", Start: func(func(error)) { started = true }}, nil)
	h := visualHit(t, visualFrame(t, d), gfx.RoleButton, "启动当前版")
	if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	frame()
	if !started {
		t.Fatal("未启动新生效版本")
	}
}

func TestHostedProcessRowMergesInfoAndActions(t *testing.T) {
	p := ProcessPanel{Load: func(deliver func(ProcessView, error)) {
		deliver(ProcessView{Active: "1.2", Rows: []ProcessRow{
			{Label: "本地 · 1.2 · PID 21", Stop: func(bool, func(error)) {}},
		}}, nil)
	}}
	p.instances = []InstanceStatus{{PID: 21, Origin: "本地", Version: "1.2", Uptime: "3 分"}}
	d := visualDriver(t, NewShell(), func(c ui.C) { ui.Column(c).Fill().Children(func() { p.View(c) }) })
	if err := d.Resize(1000, 700); err != nil {
		t.Fatal(err)
	}
	frame := visualFrame(t, d)
	pid := visualLabel(t, frame, "PID 21").Bounds
	uptime := visualLabel(t, frame, "运行 3 分").Bounds
	refresh := visualHit(t, frame, gfx.RoleButton, "刷新").Bounds
	stop := visualHit(t, frame, gfx.RoleButton, "正常退出").Bounds
	force := visualHit(t, frame, gfx.RoleButton, "强制结束").Bounds
	// 一行说完：信息徽标与动作钮竖直重叠（同一行），横向是 信息 → 刷新 → 正常退出 → 强制结束。
	overlap := func(a, b gfx.Rect) bool { return a.Y+a.Height > b.Y && b.Y+b.Height > a.Y }
	if !overlap(pid, refresh) || !overlap(uptime, stop) || !overlap(refresh, force) {
		t.Fatalf("刷新/退出钮与运行时长不同行：pid=%v uptime=%v refresh=%v stop=%v force=%v", pid, uptime, refresh, stop, force)
	}
	if !(pid.X < uptime.X && uptime.X < refresh.X && refresh.X < stop.X && stop.X < force.X) {
		t.Fatalf("行内次序不对：pid=%v uptime=%v refresh=%v stop=%v force=%v", pid, uptime, refresh, stop, force)
	}
	// 重复行已删：配对成功后不再整条重复装配层的拼接标签。
	for _, l := range visualFrame(t, d).Labels {
		if l.Value == "本地 · 1.2 · PID 21" {
			t.Fatal("重复的「Origin · 版本 · PID」标签行仍在")
		}
	}
}

func TestHostedProcessAskKill(t *testing.T) {
	panel := func(ask func() bool, stop func(force bool, done func(error))) ProcessPanel {
		return ProcessPanel{Load: func(deliver func(ProcessView, error)) {
			deliver(ProcessView{Active: "1.2", AskKill: ask, Rows: []ProcessRow{{Label: "本地 · 1.2 · PID 21", Stop: stop}}}, nil)
		}}
	}
	render := func(p ProcessPanel) *app.Driver {
		d := visualDriver(t, NewShell(), func(c ui.C) { ui.Column(c).Fill().Children(func() { p.View(c) }) })
		if err := d.Resize(1000, 700); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
		return d
	}
	click := func(d *app.Driver, s string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, s)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	// 询问开启（nil 视同开启由确认闸专项测覆盖）：先弹闸，不过闸不执行。
	killed := false
	p := panel(func() bool { return true }, func(force bool, done func(error)) { killed = true })
	d := render(p)
	click(d, "强制结束")
	visualHit(t, visualFrame(t, d), gfx.RoleButton, "确认强制结束")
	if killed {
		t.Fatal("AskKill=true 时未经确认闸就结束进程")
	}
	// 询问关闭：点击即执行，仍是强杀，不弹闸。
	p = panel(func() bool { return false }, func(force bool, done func(error)) { killed = force })
	d = render(p)
	click(d, "强制结束")
	if !killed {
		t.Fatal("AskKill=false 时强制结束没有直接执行")
	}
	for _, h := range visualFrame(t, d).Hits {
		if h.Label == "确认强制结束" {
			t.Fatal("AskKill=false 时仍弹了确认闸")
		}
	}
}

// TestHostedPresenceBadgeFollowsAction 是托管页的回归闸：启动动作落定后，
// 顶部在场彽标必须自动跟着新实测变「运行中」——不点“刷新”、不等常规节拍。
// 桩模拟装配层口径：recheck（动作后一次的在场加急重查）回调里按现场回写 m.presence。
func TestHostedPresenceBadgeFollowsAction(t *testing.T) {
	root := isolateRoot(t)
	const version = "1.2.0"
	seed(t, root, "airsnip", version, ledger.KindFetch, true)
	var running bool
	rechecks := 0
	m := NewModel()
	m.SetPresence(map[string]string{"airsnip": "未运行"})
	m.SetPresenceRecheck(func(id string) {
		rechecks++
		label := "未运行"
		if running {
			label = "运行中"
		}
		m.SetPresence(map[string]string{id: label})
	})
	m.SetProcessLoader(func(_ string, deliver func(ProcessView, error)) {
		v := ProcessView{Active: version}
		if running {
			v.Rows = []ProcessRow{{Label: "本地 · " + version + " · PID 4242"}}
		} else {
			v.Start = func(done func(error)) { running = true; done(nil) }
		}
		deliver(v, nil)
	})
	m.SetRemoteLoader(func(_ string, done func(RemoteVersions)) { done(RemoteVersions{}) })
	s := NewShell()
	m.Select("airsnip")
	s.Select("airsnip", PageHosted)
	d := visualDriver(t, s, m.Hosted)
	frame := visualFrame(t, d)
	visualLabel(t, frame, "未运行")
	hit := visualHit(t, frame, gfx.RoleButton, "启动当前版")
	if err := d.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	// 只再画一帧，且从不点任何“刷新”：彽标与进程面板都应自动反映新实测。
	frame = visualFrame(t, d)
	visualLabel(t, frame, "运行中")
	visualLabel(t, frame, "本地 · "+version+" · PID 4242")
	if rechecks != 2 { // 进页首查一次 + 动作落定一次，一次动作只重查一次，不起轮询风暴。
		t.Fatalf("在场重查次数 %d", rechecks)
	}
}
