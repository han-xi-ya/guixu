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
	mu       sync.Mutex
	running  bool
	probes   int // Status() 被页面侦查的次数（自动重探的观测点）
	cfg      taskbartb.Config
	writes   []taskbartb.Config // WriteConfig 收到的配置（表单→后端口径闸）
	restarts int                // Restart 被点的次数（手动重启的观测点）
	seq      []string           // 动作次序（"w"=写盘，"r"=重启）：先写后启的钉死位
}

func (s *taskbarFlipStub) Status() taskbartb.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probes++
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

func (s *taskbarFlipStub) WriteConfig(c taskbartb.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, c)
	s.cfg = c
	s.seq = append(s.seq, "w")
	return nil
}

func (s *taskbarFlipStub) Restart() (taskbartb.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restarts++
	s.seq = append(s.seq, "r")
	st := taskbartb.Status{Running: s.running}
	if s.running {
		st.PID, st.Instances = 4242, 1
		st.Note = "已重启生效（桩）"
	} else {
		st.Note = "未在运行，无需重启（桩）"
	}
	return st, nil
}

// TestTaskbarBadgeAutoFollowsActions 是机主反馈的回归闸：点启动/停止后，
// 状态彽标必须自己跟上动作后的实测结果，不许闪一下又退回旧侦查值、逼人手点
// 切回自动重探」。桩里全程无手动刷新钮可点。
func hasHit(d *app.Driver, label string) bool {
	d.Paint()
	for _, h := range d.Snapshot().Hits {
		if h.Label == label {
			return true
		}
	}
	return false
}

func (s *taskbarFlipStub) probeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probes
}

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
	// 「重启生效」常驻运行状态卡：没改动也能直接重启，不用先弄脏配置。
	clickHit(t, d, "重启生效")
	settle("上次操作：已重启生效（桩）")
	if restartCount(stub) < 1 {
		t.Fatal("点常驻重启钮没打到 Restart")
	}
	clickHit(t, d, "停止")
	settle("上次操作：已确认退出（桩）")
	settle("未运行")
	// 未运行时重启钮必须消失（没进程可重启，不摆死钮）。查命中区而不是
	// 屏面文字——说明行里合法地含有"重启生效"四个字。
	if hasHit(d, "重启生效") {
		t.Fatal("未运行还挂着「重启生效」钮")
	}
	// 防闪闸：切走切回触发的重读必须静默对齐——重读在途的那一帧，表单
	// 不许卸载成"正在读取盘上配置…"（机主反馈页面闪烁的根源）。
	time.Sleep(1600 * time.Millisecond)
	paint() // 这一帧起载（startLoad 在帧首触发）
	if !strings.Contains(paint(), "行为开关") {
		t.Fatal("重读配置时表单被卸载，页面会闪")
	}
	if strings.Contains(paint(), "正在读取盘上配置") {
		t.Fatal("已载入过还整屏切读盘态")
	}
	// 切走切回自动重探：没有刷新钮可点之后，离开页面再回来必须自己刷新。
	// 成帧是手动驱动的，间隔拉大即模拟"切走了一段时间"。
	before := stub.probeCount()
	time.Sleep(1600 * time.Millisecond)
	paint()
	deadline := time.Now().Add(5 * time.Second)
	for stub.probeCount() <= before {
		if time.Now().After(deadline) {
			t.Fatal("切回页面没有自动重探状态")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestTaskbarConfigRealtimeApply 钉死实时生效闭环：进页读盘后不动手不写盘；
// 点一个分段（任务栏模式→纯色）→ 去抖到点自动应用，落定行常驻；再拨一个
// 行为开关 → 第二次应用。两轮都必须全字段往返——表单没碰的键不许丢。
func TestTaskbarConfigRealtimeApply(t *testing.T) {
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
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 1100, Height: 900}), nil, headless.Options{})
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
				t.Fatalf("屏上始终没有 %q，屏面：\n%s", want, paint())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	writesCount := func() int {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		return len(stub.writes)
	}
	waitForWrites := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for writesCount() < n {
			if time.Now().After(deadline) {
				t.Fatalf("后端只收到 %d 次写盘，期望 ≥%d", writesCount(), n)
			}
			paint()
			time.Sleep(20 * time.Millisecond)
		}
	}
	settle("外观配置")
	settle("改动停手约半秒自动写入")
	if writesCount() != 0 {
		t.Fatalf("进页没动手就写盘了（%d 次）", writesCount())
	}
	clickHit(t, d, "纯色") // 第一个「纯色」分段 = 任务栏本体模式
	waitForWrites(1)
	settle("已写入")
	stub.mu.Lock()
	got := stub.writes[0]
	stub.mu.Unlock()
	if got.Mode != 3 {
		t.Fatalf("分段改动没送到位：%+v", got)
	}
	if got.Opacity != 40 || got.Color != "#112233" || got.MaximizedMode != -1 || got.TrayMode != -1 || !got.AutoReapply || !got.Log {
		t.Fatalf("未手改的键丢了：%+v", got)
	}
	clickHit(t, d, "系统默认") // 再拨一档：验证草稿连续（上一轮改动不许丢）
	waitForWrites(2)
	stub.mu.Lock()
	got2 := stub.writes[len(stub.writes)-1]
	stub.mu.Unlock()
	if got2.Mode != 4 {
		t.Fatalf("第二轮分段没送到位：%+v", got2)
	}
	if !got2.Log || !got2.AutoReapply || got2.Color != "#112233" {
		t.Fatalf("第二轮把之前的键弄丢了：%+v", got2)
	}
	// 恢复出厂：第一击只是武装（不许直接写盘），第二击整份草稿换成出厂档。
	clickHit(t, d, "恢复出厂默认")
	if n := writesCount(); n != 2 {
		t.Fatalf("第一击就落盘了（%d 次）——两步确认形同虚设", n)
	}
	clickHit(t, d, "确认恢复出厂默认（再点一次）")
	waitForWrites(3)
	stub.mu.Lock()
	got3 := stub.writes[len(stub.writes)-1]
	restarts := stub.restarts
	stub.mu.Unlock()
	if got3 != taskbartb.DefaultConfig() {
		t.Fatalf("恢复出厂送的不是出厂档：\n got %+v\nwant %+v", got3, taskbartb.DefaultConfig())
	}
	if restarts != 0 {
		t.Fatalf("没在运行却擅自重启了 %d 次", restarts)
	}
	// 运行中改配置：只写盘挂「重启生效」，机主点它之前进程不许被碰。
	clickHit(t, d, "启动")
	settle("运行中 · PID 4242")
	clickHit(t, d, "模糊") // 任务栏模式 → 模糊
	waitForWrites(4)
	settle("任务栏外观还吃着旧配置")
	if n := restartCount(stub); n != 0 {
		t.Fatalf("自动写盘顺手重启了（%d 次）——机主要的是手动", n)
	}
	clickHit(t, d, "重启生效")
	settle("已重启生效（桩）")
	// 机主实测坑②的回归闸：Switch 的点击发生在 view 之前，帧首 diff 抓不到
	// ——拨开关必须照样进脏判定并自动落盘（HideTrayIcon 不生效的根因）。
	clickHit(t, d, "写运行日志（排障用）")
	waitForWrites(5)
	stub.mu.Lock()
	got5 := stub.writes[len(stub.writes)-1]
	stub.mu.Unlock()
	if got5.Log {
		t.Fatalf("拨 Switch 没进脏判定，日志开关没落盘：%+v", got5)
	}
	// 机主实测坑①的回归闸：拨完开关不到 600ms 就点重启——去抖泵还没跑，
	// 动作必须自己把草稿冲上盘再重启，顺序钉死 "w" 在 "r" 前。
	clickHit(t, d, "纯色")
	clickHit(t, d, "重启生效")
	settle("已重启生效（桩）")
	stub.mu.Lock()
	seq := strings.Join(stub.seq, "")
	lastWrite := stub.writes[len(stub.writes)-1]
	stub.mu.Unlock()
	if !strings.HasSuffix(seq, "wr") {
		t.Fatalf("竞态下没做到先写后重启，动作次序：%s", seq)
	}
	if lastWrite.Mode != 3 {
		t.Fatalf("重启前冲刷的不是最新草稿：%+v", lastWrite)
	}
	deadline := time.Now().Add(5 * time.Second)
	for restartCount(stub) < 1 {
		if time.Now().After(deadline) {
			t.Fatal("点「重启生效」没有打到后端 Restart")
		}
		paint()
		time.Sleep(10 * time.Millisecond)
	}
	// 重启落定后待重启标记必须翻篇：连画多帧都不许再冒出黄字（也堵死
	// "动作冲刷完泵又补一班冗余写盘把待重启翻回真"的坑）。
	for range 12 {
		if strings.Contains(paint(), "还吃着旧配置") {
			t.Fatal("重启成功后仍挂着「待重启」")
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func restartCount(s *taskbarFlipStub) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restarts
}
