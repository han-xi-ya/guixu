package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 任务状态机与进度口径的判据。
//
// 钉的全是"对机主说真话"那几条：终态必解除 busy、迟到的进度不许重新锁屏、
// 取消不是失败、不可取消段不许谎称已取消、词表外的阶段词一律拒收。
// 并发是真测（goroutine + channel 握手，不靠 sleep 猜时序），全套跑 -race。

// ---- 手边工具 ----

// fakeClock 是给耗时口径用的假时钟（判据不许依赖真实墙上时间）。
type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func newTestHub(t *testing.T) (*Hub, *fakeClock) {
	t.Helper()
	clock := &fakeClock{at: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	h := NewHub()
	h.Now = clock.Now
	t.Cleanup(func() {
		if h.Busy() {
			t.Errorf("用例结束时还有没收工的单：busy 没解除（这一家在屏上永远点不动）")
		}
	})
	return h, clock
}

// waitFor 轮询到条件成立（只用于等 goroutine 交接，不用于猜业务时序）。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("等不到：%s", what)
}

// snap 取某编号的当前快照（找不到就致命 —— 台账本该留着它）。
func snap(t *testing.T, h *Hub, id string) Task {
	t.Helper()
	for _, tk := range h.Snapshot() {
		if tk.ID == id {
			return tk
		}
	}
	t.Fatalf("台账上没有 %s（Snapshot = %+v）", id, h.Snapshot())
	return Task{}
}

// waitTerminal 等某编号收工并返回终态快照。
func waitTerminal(t *testing.T, h *Hub, id string) Task {
	t.Helper()
	waitFor(t, "任务 "+id+" 收工", func() bool { return snap(t, h, id).State.IsFinal() })
	return snap(t, h, id)
}

// ---- ① 状态机与阶段词表 ----

func TestTaskStateWordsAreHumanAndClosed(t *testing.T) {
	cases := []struct {
		st      TaskState
		want    string
		isFinal bool
	}{
		{Queued, "排队中", false},
		{Running, "进行中", false},
		{Succeeded, "完成", true},
		{Failed, "失败", true},
		{Cancelled, "已取消", true},
	}
	for _, c := range cases {
		if got := c.st.String(); got != c.want {
			t.Errorf("档位 %d 的话术 = %q，想要 %q", c.st, got, c.want)
		}
		if got := c.st.IsFinal(); got != c.isFinal {
			t.Errorf("%s 的终态判定 = %v，想要 %v", c.st, got, c.isFinal)
		}
	}
	// 状态机之外没有第六档：塞进来一个没登记的取值必须明说"读不懂"，
	// 不许悄悄冒充某一档（幻影档就是自欺，也是"quitting"那条反例的病根）。
	phantom := TaskState(99)
	if got := phantom.String(); !strings.Contains(got, "无法判定") {
		t.Errorf("没登记的档位话术 = %q，想要它承认读不懂", got)
	}
	if phantom.IsFinal() {
		t.Errorf("没登记的档位被判成终态 —— 会把 busy 悄悄解掉")
	}
}

func TestTaskStageTableIsSingleSource(t *testing.T) {
	want := []Stage{"刷新状态", "拉取版本", "安装", "卸载", "启动", "停止", "唤窗", "删除安装包缓存"}
	got := Stages()
	if len(got) != len(want) {
		t.Fatalf("阶段词表 %d 枚，想要 %d 枚：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("词表第 %d 枚 = %q，想要 %q", i+1, got[i], want[i])
		}
		if !got[i].Valid() {
			t.Errorf("%q 自称不在词表里", got[i])
		}
	}
	// 交出去的是副本，界面改不动词表原件。
	got[0] = "瞎改"
	if Stages()[0] != StageRefresh {
		t.Errorf("Stages() 交出了内部切片 —— 词表能被外面改")
	}

	h, _ := newTestHub(t)
	_, err := h.Submit(Stage("准备中"), "someone", func(context.Context, Reporter) error { return nil })
	if !errors.Is(err, ErrBadStage) {
		t.Fatalf("词表外的阶段词没被拒，得到 %v", err)
	}
	if !strings.Contains(err.Error(), "界面不许自己造词") {
		t.Errorf("拒词回执没说不许造词：%v", err)
	}
	for _, bad := range []Stage{"", " ", "quitting", "安装 "} {
		if bad.Valid() {
			t.Errorf("%q 被当成合法阶段词（词表松了）", bad)
		}
		if _, err := h.Submit(bad, "someone", func(context.Context, Reporter) error { return nil }); !errors.Is(err, ErrBadStage) {
			t.Errorf("Submit(%q) = %v，想要 ErrBadStage", bad, err)
		}
	}
	if h.Busy() {
		t.Errorf("被拒的提交留下了 busy 残迹")
	}
	if len(h.Snapshot()) != 0 {
		t.Errorf("被拒的提交进了台账：%+v", h.Snapshot())
	}
}

// ---- ② 提交→跑→成功：状态序列、busy 起止、进度口径 ----

func TestTaskLifecycleQueuedToSucceeded(t *testing.T) {
	h, clock := newTestHub(t)
	entered := make(chan struct{})
	reported := make(chan struct{})
	finish := make(chan struct{})
	tail := make(chan struct{})

	taken, err := h.Submit(StageInstall, "someone", func(ctx context.Context, report Reporter) error {
		report(1, 0) // 总量还不知道：这一路没有可知的分母
		close(entered)
		<-finish
		report(100, 100) // 数据跑完了，收尾（复核+改名+记账）还没做
		close(reported)
		<-tail // 工作体仍没返回 —— 这一刻必须还读不到 100%
		return nil
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	// 受理那一刻必然是排队中（不是"进行中"、更不是"完成"）。
	if taken.State != Queued {
		t.Errorf("受理快照 = %s，想要排队中", taken.State)
	}
	if taken.ID == "" || taken.Kind != StageInstall || taken.Target != "someone" {
		t.Errorf("受理回执缺字段：%+v", taken)
	}
	if _, known := taken.Progress(); known {
		t.Errorf("还没有进度事件源就该报 known=false（不许造进度）")
	}
	if !strings.Contains(taken.Message(), "排队中") {
		t.Errorf("受理话术 = %q", taken.Message())
	}
	if !h.Busy() {
		t.Errorf("受理后 Busy=false —— 一目标一单的闸此刻是空的")
	}
	seen := []TaskState{taken.State}

	<-entered // 真开跑（握手，不是 sleep）
	cur, ok := h.Current("someone")
	if !ok {
		t.Fatalf("Current 说这一家没活，可工作体正在跑")
	}
	if cur.State != Running {
		t.Errorf("开跑后的档位 = %s，想要进行中", cur.State)
	}
	seen = append(seen, cur.State)
	if p, known := cur.Progress(); known || p != 0 {
		t.Errorf("total=0 时 Progress = (%d, known=%v)，想要 (0, false) —— 没分母就不许画百分比", p, known)
	}

	// 分母已知之后才是真百分比（口径由工作体上报，界面不参与算）。
	h.report(liveEntry(t, h, cur.ID), 30, 100)
	live := snap(t, h, cur.ID)
	if p, known := live.Progress(); !known || p != 30 {
		t.Errorf("进度 = %d%%(known=%v)，想要 30%%", p, known)
	}
	if msg := live.Message(); !strings.Contains(msg, "安装中…") || !strings.Contains(msg, "30%") {
		t.Errorf("运行中话术 = %q，想要带阶段词和百分比", msg)
	}

	clock.Advance(2500 * time.Millisecond)
	close(finish)
	<-reported
	if p, _ := snap(t, h, cur.ID).Progress(); p != 99 {
		t.Errorf("done==total 而工作体还没返回，进度 = %d%%，想要封顶 99%%", p)
	}
	if st := snap(t, h, cur.ID).State; st != Running {
		t.Errorf("工作体还没返回，档位却是 %s", st)
	}
	close(tail) // 收尾放行，工作体这才返回

	fin := waitTerminal(t, h, cur.ID)
	seen = append(seen, fin.State)
	if fmt.Sprint(seen) != "[排队中 进行中 完成]" {
		t.Errorf("状态序列 = %v，想要 排队中→进行中→完成", seen)
	}
	if p, known := fin.Progress(); p != 100 || !known {
		t.Errorf("成功后进度 = %d%%(known=%v)，想要 100%%", p, known)
	}
	if h.Busy() {
		t.Errorf("成功没收了 busy —— 终态必解除")
	}
	if _, ok := h.Current("someone"); ok {
		t.Errorf("成功后 Current 还说这一家有活")
	}
	msg := fin.Message()
	if !strings.Contains(msg, "安装完成") || !strings.Contains(msg, "someone") || !strings.Contains(msg, "2.5 秒") {
		t.Errorf("成功话术 = %q，想要带阶段词、目标与耗时", msg)
	}
	// 收工之后同一目标可以再开一单（闸只挡在跑的那一单）。
	again, err := h.Submit(StageRefresh, "someone", func(context.Context, Reporter) error { return nil })
	if err != nil {
		t.Fatalf("收工后重新受理失败：%v", err)
	}
	waitTerminal(t, h, again.ID)
}

// liveEntry 拿某一单的活记录（判据专用）：用于模拟"工作体在跑，进度事件从别处来"。
func liveEntry(t *testing.T, h *Hub, id string) *entry {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.locateLocked(id)
	if e == nil {
		t.Fatalf("台账上找不到 %s", id)
	}
	return e
}

// ---- ③ 一目标一单 ----

func TestTaskSameTargetSecondOrderRejected(t *testing.T) {
	h, _ := newTestHub(t)
	started := make(chan struct{})
	release := make(chan struct{})

	first, err := h.Submit(StageUninstall, "someone", func(ctx context.Context, report Reporter) error {
		close(started)
		<-release
		return ctx.Err()
	})
	if err != nil {
		t.Fatalf("第一单受理失败：%v", err)
	}
	<-started

	_, err = h.Submit(StageInstall, "someone", func(context.Context, Reporter) error { return nil })
	if !errors.Is(err, ErrTargetBusy) {
		t.Fatalf("同目标第二单竟然被受理了：%v", err)
	}
	var busy *TargetBusyError
	if !errors.As(err, &busy) {
		t.Fatalf("拒单回执不是 *TargetBusyError：%T", err)
	}
	// 回执必须指名"已有谁在跑"：目标、阶段、编号、跑了多久。
	if busy.ID != first.ID || busy.Kind != StageUninstall || busy.Target != "someone" {
		t.Errorf("拒单回执指错了人：%+v（想要 %s / 卸载 / someone）", busy, first.ID)
	}
	text := err.Error()
	for _, frag := range []string{"someone", "卸载中…", first.ID, "同一目标同时只许一单"} {
		if !strings.Contains(text, frag) {
			t.Errorf("拒单话术缺 %q：%s", frag, text)
		}
	}
	if !h.Busy() {
		t.Errorf("第二单被拒却把第一单的 busy 弄丢了")
	}
	if len(h.Snapshot()) != 1 {
		t.Errorf("被拒的第二单进了台账（%d 条）—— 屏上会多出一条没在跑的任务", len(h.Snapshot()))
	}

	// 换个目标不受这条闸管。
	other, err := h.Submit(StageStart, "someone-else", func(ctx context.Context, report Reporter) error {
		<-release
		return ctx.Err()
	})
	if err != nil {
		t.Fatalf("不同目标被误拒：%v", err)
	}
	if _, ok := h.Current("someone-else"); !ok {
		t.Errorf("第二家没有活，可它正在跑")
	}

	// 真并发抢同一个目标：六路同时 Submit，只许一单进门。
	var wg sync.WaitGroup
	var ok32 int32
	gate := make(chan struct{})
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			_, err := h.Submit(StageStop, "contested", func(ctx context.Context, report Reporter) error {
				<-release
				return ctx.Err()
			})
			if err == nil {
				atomic.AddInt32(&ok32, 1)
			} else if !errors.Is(err, ErrTargetBusy) {
				t.Errorf("抢单得到意外错误：%v", err)
			}
		}()
	}
	close(gate)
	wg.Wait()
	if got := atomic.LoadInt32(&ok32); got != 1 {
		t.Errorf("同目标并发抢单成功 %d 单，想要 1", got)
	}
	if n := len(h.Snapshot()); n != 3 {
		t.Errorf("台账里 %d 条，想要 3（被拒的五条不许留档）", n)
	}

	close(release)
	waitFor(t, "三单都收工", func() bool { return !h.Busy() })
	for _, id := range []string{first.ID, other.ID} {
		if st := snap(t, h, id).State; !st.IsFinal() {
			t.Errorf("%s 收工后档位还是 %s", id, st)
		}
	}
	// 闸放开之后同一目标重新受理要成。
	after, err := h.Submit(StageUninstall, "someone", func(context.Context, Reporter) error { return nil })
	if err != nil {
		t.Fatalf("前一单收工后仍被拒：%v", err)
	}
	waitTerminal(t, h, after.ID)
}

// ---- ④ 取消 ----

func TestTaskCancelHonoredBecomesCancelledNotFailed(t *testing.T) {
	h, _ := newTestHub(t)
	loops := make(chan struct{})
	done := make(chan struct{})

	taken, err := h.Submit(StageFetchVer, "someone", func(ctx context.Context, report Reporter) error {
		defer close(done)
		report(100, 100) // 拉完了，还剩校验/收尾
		close(loops)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	<-loops
	if p, _ := snap(t, h, taken.ID).Progress(); p != 99 {
		t.Errorf("done==total 而状态仍在跑，进度 = %d%%，想要封顶 99%%", p)
	}
	if err := h.Cancel(taken.ID); err != nil {
		t.Fatalf("可取消段里取消竟然报错：%v", err)
	}
	if m := snap(t, h, taken.ID).Message(); !strings.Contains(m, deferredPhrase) {
		t.Errorf("运行中话术 = %q，想要带上「%s」", m, deferredPhrase)
	}
	<-done
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Cancelled {
		t.Fatalf("取消后的档位 = %s，想要已取消", fin.State)
	}
	if !fin.CancelRequested() {
		t.Errorf("取消请求没记账 —— 界面不知道钮已经按过，会再画一颗")
	}
	msg := fin.Message()
	if !strings.Contains(msg, "已取消") || !strings.Contains(msg, "不是失败") {
		t.Errorf("取消话术 = %q，想要中性且明说不是失败", msg)
	}
	if strings.Contains(msg, "失败（") {
		t.Errorf("取消被说成了失败：%q", msg)
	}
	if p, _ := fin.Progress(); p == 100 {
		t.Errorf("中途取消却显示 100%% —— 只有真成功才许满格")
	}
	if h.Busy() {
		t.Errorf("取消没收了 busy")
	}
	// 取消之后名额必须放开，否则这一家永远点不动。
	again, err := h.Submit(StageFetchVer, "someone", func(context.Context, Reporter) error { return nil })
	if err != nil {
		t.Fatalf("取消后重新受理失败：%v", err)
	}
	waitTerminal(t, h, again.ID)
}

func TestTaskCancelInsideUncancellableSaysSo(t *testing.T) {
	h, _ := newTestHub(t)
	inside := make(chan struct{})
	release := make(chan struct{})

	taken, err := h.Submit(StageInstall, "someone", func(ctx context.Context, report Reporter) error {
		return RunUncancellable(ctx, func() error {
			close(inside)
			<-release // 这一段就是停不下来（落位改名 / 已发出的 Win32 调用）
			return nil
		})
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	<-inside

	err = h.Cancel(taken.ID)
	if !errors.Is(err, ErrCancelDeferred) {
		t.Fatalf("不可取消段里取消没回 ErrCancelDeferred：%v", err)
	}
	if !strings.Contains(err.Error(), deferredPhrase) {
		t.Errorf("推迟取消的回话 = %q，想要原样说「%s」，不许谎称已取消", err, deferredPhrase)
	}
	live := snap(t, h, taken.ID)
	if live.State != Running {
		t.Errorf("请求取消后档位 = %s，想要仍在进行中（活儿还在这段里）", live.State)
	}
	if !live.InUncancellable() {
		t.Errorf("InUncancellable=false —— 界面就会画一颗点了不生效的取消钮（红线 A5）")
	}
	if !live.CancelRequested() {
		t.Errorf("取消请求没记上账")
	}
	if !strings.Contains(live.Message(), deferredPhrase) {
		t.Errorf("运行中话术 = %q，想要带上「%s」", live.Message(), deferredPhrase)
	}
	if !h.Busy() {
		t.Errorf("不可取消段里 busy 被取消请求解掉了 —— 这是谎")
	}

	close(release) // 这一段自己收的手
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Succeeded {
		t.Fatalf("不可取消段走完后档位 = %s，想要完成（活确实干完了）", fin.State)
	}
	if fin.InUncancellable() {
		t.Errorf("出段后 InUncancellable 还挂着 —— 圈没解干净")
	}
	if !strings.Contains(fin.Message(), "取消没赶上") {
		t.Errorf("成功话术没交代取消到底生效没有：%q", fin.Message())
	}
}

func TestTaskUncancellableGuardNestsAndReleasesOnPanic(t *testing.T) {
	h, _ := newTestHub(t)
	leftInner := make(chan struct{})
	leaveOuter := make(chan struct{})
	release := make(chan struct{})

	taken, err := h.Submit(StageStart, "someone", func(ctx context.Context, report Reporter) error {
		return RunUncancellable(ctx, func() error { // 外圈
			if err := RunUncancellable(ctx, func() error { // 内圈
				<-release
				return nil
			}); err != nil {
				return err
			}
			close(leftInner) // 此刻仍在外面那一圈里
			<-leaveOuter
			return nil
		})
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	waitFor(t, "进了内圈", func() bool { return snap(t, h, taken.ID).InUncancellable() })
	if err := h.Cancel(taken.ID); !errors.Is(err, ErrCancelDeferred) {
		t.Errorf("圈里取消 = %v，想要推迟", err)
	}
	close(release)
	<-leftInner
	// 嵌套计数：只解掉内圈还不许算"可取消"，否则屏上的取消钮又成了假钮。
	if !snap(t, h, taken.ID).InUncancellable() {
		t.Errorf("出内圈就被判成可取消 —— 外层那段照样收不了手")
	}
	if err := h.Cancel(taken.ID); !errors.Is(err, ErrCancelDeferred) {
		t.Errorf("套着外圈还回 %v，想要推迟", err)
	}
	close(leaveOuter)
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Succeeded {
		t.Errorf("两层都出圈后的档位 = %s，想要完成", fin.State)
	}
	if fin.InUncancellable() {
		t.Errorf("两层都出圈了还挂着不可取消")
	}

	// panic 也必须解圈，否则这一家永远"收不了手"。
	boom, err := h.Submit(StageWake, "boom", func(ctx context.Context, report Reporter) error {
		RunUncancellable(ctx, func() error { panic("手一抖") })
		return nil
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	bombed := waitTerminal(t, h, boom.ID)
	if bombed.State != Failed {
		t.Errorf("panic 后档位 = %s，想要失败", bombed.State)
	}
	if !strings.Contains(bombed.Detail, "手一抖") {
		t.Errorf("panic 原因没带出来：%q", bombed.Detail)
	}
	if bombed.InUncancellable() {
		t.Errorf("panic 后圈没解 —— 这一家会说「永远收不了手」")
	}
	// ctx 不是本层派下来的（装配层忘了往下传）：等同直接跑，不许崩。
	var ran bool
	if err := RunUncancellable(context.Background(), func() error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("裸 ctx 下 RunUncancellable = (%v, ran=%v)，想要照常跑完", err, ran)
	}
	if err := RunUncancellable(context.Background(), nil); err != nil {
		t.Errorf("没有正文时 RunUncancellable = %v，想要没事发生", err)
	}
}

func TestTaskCancelOnGoneOrFinishedStatesIt(t *testing.T) {
	h, _ := newTestHub(t)
	if err := h.Cancel("t0"); !errors.Is(err, ErrTaskGone) {
		t.Errorf("空台账取消 = %v，想要「不在台账上」", err)
	}
	if err := h.Cancel(""); !errors.Is(err, ErrTaskGone) {
		t.Errorf("空编号取消 = %v，想要「不在台账上」", err)
	}
	taken, err := h.Submit(StageRefresh, "someone", func(context.Context, Reporter) error { return nil })
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	waitTerminal(t, h, taken.ID)
	err = h.Cancel(taken.ID)
	if !errors.Is(err, ErrTaskDone) {
		t.Fatalf("对已收工的单取消 = %v，想要「已经收工」", err)
	}
	if !strings.Contains(err.Error(), "取消对它没用") {
		t.Errorf("回执照称取消生效了：%v", err)
	}
	if h.Busy() {
		t.Errorf("对已收工的单取消把 busy 又点着了")
	}
}

// ---- ④b 取消不替真失败遮羞 ----

func TestTaskCancelRequestDoesNotLaunderRealFailure(t *testing.T) {
	h, _ := newTestHub(t)
	hold := make(chan struct{})
	entered := make(chan struct{})
	taken, err := h.Submit(StageInstall, "someone", func(ctx context.Context, report Reporter) error {
		close(entered)
		<-hold
		// 真失败：与取消无关（取消请求不许把它演成"已取消"）。
		return errors.New("解包完没找到锚点文件")
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	<-entered
	if err := h.Cancel(taken.ID); err != nil {
		t.Fatalf("取消请求失败：%v", err)
	}
	close(hold)
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Failed {
		t.Fatalf("按过取消但错不是取消引起的，档位 = %s，想要失败", fin.State)
	}
	msg := fin.Message()
	if !strings.Contains(msg, "解包完没找到锚点文件") {
		t.Errorf("真失败的原因被吞了：%q", msg)
	}
	if !strings.Contains(msg, "按过取消") {
		t.Errorf("话术没交代期间按过取消：%q", msg)
	}
	if h.Busy() {
		t.Errorf("没收了 busy")
	}
}

func TestTaskWorkCancelingItselfWithoutRequestIsFailure(t *testing.T) {
	h, _ := newTestHub(t)
	// 工作体自己拿别的 ctx 收手（没人让它取消）—— 这是失败，不是中性档。
	taken, err := h.Submit(StageStop, "someone", func(ctx context.Context, report Reporter) error {
		return fmt.Errorf("中途自己退场: %w", context.Canceled)
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Failed {
		t.Fatalf("没人请求取消却落到 %s，想要失败（中性档只给真被取消的单）", fin.State)
	}
	if !strings.Contains(fin.Message(), "中途自己退场") {
		t.Errorf("原因没带出来：%q", fin.Message())
	}
	if fin.CancelRequested() {
		t.Errorf("凭空记了取消请求")
	}
}

// ---- ⑤ busy 的硬账 ----

func TestTaskLateProgressCannotReBusy(t *testing.T) {
	h, _ := newTestHub(t)
	var late Reporter
	taken, err := h.Submit(StagePurgeCache, "someone", func(ctx context.Context, report Reporter) error {
		report(1, 2)
		late = report // 扣下回调，等收工之后再打
		return nil
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Succeeded || h.Busy() {
		t.Fatalf("先确认已收工：%+v busy=%v", fin, h.Busy())
	}
	if late == nil {
		t.Fatal("工作体没扣下进度回调")
	}
	// 迟到的进度（收尾事件晚到一帧）—— 旧实现档案 #13 的同型坑。
	late(2, 2)
	late(9999, 1)
	if h.Busy() {
		t.Errorf("迟到的进度把 busy 重新置真了 —— 屏会自己锁死")
	}
	after := snap(t, h, taken.ID)
	if after.State != Succeeded {
		t.Errorf("迟到的进度把终态改成了 %s", after.State)
	}
	if p, _ := after.Progress(); p != 100 {
		t.Errorf("迟到的进度把成功读成了 %d%%", p)
	}
	if _, ok := h.Current("someone"); ok {
		t.Errorf("迟到的进度把这一家又登记成有活")
	}

	// 失败态同样不许被晚到的事件洗白或复活。
	var lateFail Reporter
	bad, err := h.Submit(StageInstall, "someone", func(ctx context.Context, report Reporter) error {
		report(1, 10)
		lateFail = report
		return errors.New("摘要对不上")
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	waitTerminal(t, h, bad.ID)
	lateFail(10, 10)
	if h.Busy() {
		t.Errorf("失败之后的进度上报把 busy 置真了")
	}
	if st := snap(t, h, bad.ID).State; st != Failed {
		t.Errorf("失败态被改成 %s", st)
	}
	// 排队期间（还没进工作体）也不许被迟到事件改档。
	if st := waitTerminal(t, h, bad.ID).State; st != Failed {
		t.Errorf("复查失败态 = %s", st)
	}
}

func TestTaskSubmitRejectionsLeaveNoBusy(t *testing.T) {
	h, _ := newTestHub(t)
	nop := func(context.Context, Reporter) error { return nil }
	cases := []struct {
		name   string
		kind   Stage
		target string
		fn     Work
		claim  string
	}{
		{"没有工作体", StageInstall, "someone", nil, "没有工作体"},
		{"目标空着", StageInstall, "   ", nop, "要有目标"},
		{"目标没填", StageInstall, "", nop, "要有目标"},
		{"阶段词是造出来的", Stage("编译"), "someone", nop, "阶段词"},
	}
	for _, c := range cases {
		if _, err := h.Submit(c.kind, c.target, c.fn); err == nil {
			t.Errorf("%s：竟然受理成功了", c.name)
			continue
		} else if !strings.Contains(err.Error(), c.claim) {
			t.Errorf("%s：回执 %q 没写「%s」", c.name, err, c.claim)
		}
	}
	if h.Busy() {
		t.Errorf("投不出去的单留下了 busy（投递失败必须立即解除）")
	}
	if n := len(h.Snapshot()); n != 0 {
		t.Errorf("投不出去的单进了台账（%d 条）", n)
	}
}

func TestTaskPanicClearsBusyWithReason(t *testing.T) {
	h, _ := newTestHub(t)
	taken, err := h.Submit(StageStop, "someone", func(ctx context.Context, report Reporter) error {
		report(5, 10)
		panic("崩在第一行")
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Failed {
		t.Errorf("panic 后档位 = %s，想要失败", fin.State)
	}
	msg := fin.Message()
	if !strings.Contains(msg, "停止失败") || !strings.Contains(msg, "崩在第一行") {
		t.Errorf("话术 = %q，想要带阶段与原因（投出去就崩也要说清为什么）", msg)
	}
	if h.Busy() {
		t.Errorf("崩掉的任务留下了 busy —— 这一家永远点不动了")
	}
	if p, known := fin.Progress(); !known || p == 100 {
		t.Errorf("崩在半路却报 (%d, known=%v)，想要停在原处", p, known)
	}
}

func TestTaskFailureCarriesReasonAndClearsBusy(t *testing.T) {
	h, _ := newTestHub(t)
	taken, err := h.Submit(StageInstall, "someone", func(ctx context.Context, report Reporter) error {
		report(70, 100)
		return errors.New("解包完没找到锚点文件")
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	fin := waitTerminal(t, h, taken.ID)
	if fin.State != Failed {
		t.Fatalf("档位 = %s，想要失败", fin.State)
	}
	msg := fin.Message()
	if !strings.Contains(msg, "安装失败（someone）：解包完没找到锚点文件") {
		t.Errorf("失败话术 = %q，想要「阶段失败（目标）：原因」", msg)
	}
	if h.Busy() {
		t.Errorf("失败没收了 busy")
	}
	if p, _ := fin.Progress(); p != 70 {
		t.Errorf("失败停在 %d%%，想要 70%%（原样停在出事的地方）", p)
	}
	after, err := h.Submit(StageInstall, "someone", func(context.Context, Reporter) error { return nil })
	if err != nil {
		t.Errorf("失败后同一目标被永久锁住：%v", err)
	} else {
		waitTerminal(t, h, after.ID)
	}
}

// ---- ⑥ 进度与话术的纯口径 ----

func TestTaskProgressCapRules(t *testing.T) {
	cases := []struct {
		name        string
		tk          Task
		wantPercent int
		wantKnown   bool
	}{
		{"没有事件源", Task{State: Running}, 0, false},
		{"分母为零", Task{State: Running, reported: true, done: 5, total: 0}, 0, false},
		{"分母为负", Task{State: Running, reported: true, done: 5, total: -1}, 0, false},
		{"跑完但没收尾", Task{State: Running, reported: true, done: 100, total: 100}, 99, true},
		{"事件源报乱", Task{State: Running, reported: true, done: 300, total: 100}, 99, true},
		{"半程", Task{State: Running, reported: true, done: 35, total: 100}, 35, true},
		{"排队中", Task{State: Queued, reported: true, done: 30, total: 100}, 30, true},
		{"成功", Task{State: Succeeded}, 100, true},
		{"失败停在半路", Task{State: Failed, reported: true, done: 40, total: 100}, 40, true},
		{"取消停在半路", Task{State: Cancelled, reported: true, done: 40, total: 100}, 40, true},
		{"负数读数", Task{State: Running, reported: true, done: -7, total: 100}, 0, true},
	}
	for _, c := range cases {
		got, known := c.tk.Progress()
		if got != c.wantPercent || known != c.wantKnown {
			t.Errorf("%s：Progress = (%d, %v)，想要 (%d, %v)",
				c.name, got, known, c.wantPercent, c.wantKnown)
		}
	}
	// 非成功态永远不许 100 —— "已是最新"式谎话的根就在这里。
	for _, st := range []TaskState{Queued, Running, Failed, Cancelled} {
		if p, _ := (Task{State: st, reported: true, done: 1 << 40, total: 1 << 40}).Progress(); p == 100 {
			t.Errorf("%s 档算出了 100%%", st)
		}
	}
	// 大数不许溢出成负数。
	if p, _ := (Task{State: Running, reported: true, done: 9e15, total: 1e16}).Progress(); p < 0 || p > 99 {
		t.Errorf("大数进度 = %d%%，想要 0~99", p)
	}
}

func TestTaskMessagesNeverMixFailureWithCancel(t *testing.T) {
	failed := Task{ID: "t1", Kind: StageInstall, Target: "someone", State: Failed, Detail: "官方摘要与账上的对不上"}
	cancelled := Task{ID: "t2", Kind: StageInstall, Target: "someone", State: Cancelled, Detail: "context canceled"}
	fm, cm := failed.Message(), cancelled.Message()
	if !strings.Contains(fm, "安装失败") || !strings.Contains(fm, "官方摘要") {
		t.Errorf("失败话术 = %q", fm)
	}
	if !strings.Contains(cm, "不是失败") || strings.Contains(cm, "安装失败") {
		t.Errorf("取消话术 = %q，想要中性且不与失败互混", cm)
	}
	if !strings.Contains(cm, "context canceled") {
		t.Errorf("取消话术没交代收手时报了什么：%q", cm)
	}
	// 失败不许空着原因（做不到就明说自己没原因，不许演成"操作失败"）。
	if m := (Task{ID: "t3", Kind: StageUninstall, Target: "someone", State: Failed}).Message(); !strings.Contains(m, "没给原因") {
		t.Errorf("没原因的失败话术 = %q", m)
	}
	if m := (Task{ID: "t4", Kind: StageWake, Target: "x", State: Queued}).Message(); !strings.Contains(m, "排队中") || !strings.Contains(m, "t4") {
		t.Errorf("排队话术 = %q，想要带编号（取消要用它）", m)
	}
	if m := (Task{ID: "t5", Kind: StageWake, Target: "x", State: TaskState(77)}).Message(); !strings.Contains(m, "无法判定") {
		t.Errorf("没登记的档位话术 = %q，想要它承认读不懂", m)
	}
	// 成功 + 发过取消请求 = 必须说"取消没赶上"，不许演成取消生效了。
	if m := (Task{ID: "t6", Kind: StageInstall, Target: "x", State: Succeeded, cancelReq: true}).Message(); !strings.Contains(m, "取消没赶上") {
		t.Errorf("成功话术 = %q", m)
	}
}

func TestTaskHumanDurationIsBackendOnly(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0 毫秒"},
		{0, "0 毫秒"},
		{900 * time.Millisecond, "900 毫秒"},
		{2500 * time.Millisecond, "2.5 秒"},
		{90 * time.Second, "1 分 30 秒"},
	}
	for _, c := range cases {
		if got := humanDur(c.d); got != c.want {
			t.Errorf("humanDur(%v) = %q，想要 %q", c.d, got, c.want)
		}
	}
}

// ---- ⑦ 台账本身：历史上限、并发混打、取消与开跑的抢跑 ----

func TestTaskHistoryIsBounded(t *testing.T) {
	h, _ := newTestHub(t)
	var last string
	for i := range finishedKeep + 30 {
		taken, err := h.Submit(StageRefresh, fmt.Sprintf("target-%03d", i),
			func(context.Context, Reporter) error { return nil })
		if err != nil {
			t.Fatalf("第 %d 单受理失败：%v", i, err)
		}
		last = taken.ID
	}
	waitFor(t, "全部收工", func() bool { return !h.Busy() })
	all := h.Snapshot()
	if len(all) > finishedKeep {
		t.Errorf("历史留了 %d 条，上限 %d —— 界面每帧轮询就是内存漏勺", len(all), finishedKeep)
	}
	if all[len(all)-1].ID != last {
		t.Errorf("最新一单被裁掉了（尾巴 = %s，想要 %s）", all[len(all)-1].ID, last)
	}
	if st := all[len(all)-1].State; !st.IsFinal() {
		t.Errorf("最新一单档位 = %s", st)
	}
}

func TestTaskConcurrentMixedTraffic(t *testing.T) {
	h, _ := newTestHub(t)
	release := make(chan struct{})
	var accepted, rejected int32
	var wg sync.WaitGroup
	var cancelled int32

	for i := range 24 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			target := fmt.Sprintf("target-%d", i%6)
			taken, err := h.Submit(StageInstall, target, func(ctx context.Context, report Reporter) error {
				for n := int64(1); n <= 5; n++ {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					report(n, 10)
					<-release
				}
				return ctx.Err()
			})
			if err != nil {
				if !errors.Is(err, ErrTargetBusy) {
					t.Errorf("抢不到名额的回执不是 ErrTargetBusy：%v", err)
				}
				atomic.AddInt32(&rejected, 1)
				return
			}
			atomic.AddInt32(&accepted, 1)
			if taken.ID == "" || taken.Target != target || taken.Kind != StageInstall {
				t.Errorf("受理回执字段不对：%+v（想要 %s / 安装）", taken, target)
			}
			// 界面侧：每帧轮询同一份台账，与写入方真并发（-race 才有意义）。
			for range 20 {
				for _, tk := range h.Snapshot() {
					_, _ = tk.Progress()
					_ = tk.Message()
					if tk.State == Cancelled && !tk.CancelRequested() {
						t.Errorf("%s 标了已取消却没记取消请求", tk.ID)
					}
				}
				if cur, ok := h.Current(target); ok && cur.ID != taken.ID {
					t.Errorf("Current 报的编号与受理回执不符：%s vs %s", cur.ID, taken.ID)
				}
				_ = h.Busy()
			}
		}(i)
	}
	waitFor(t, "24 个提交都有回执", func() bool {
		return atomic.LoadInt32(&accepted)+atomic.LoadInt32(&rejected) == 24
	})
	// 一边跑一边取消（取消无视 busy，也不受 busy 阻拦）。
	var cancellers sync.WaitGroup
	for range 4 {
		cancellers.Add(1)
		go func() {
			defer cancellers.Done()
			for range 15 {
				for _, tk := range h.Snapshot() {
					if tk.State.IsFinal() {
						continue
					}
					if h.Cancel(tk.ID) == nil {
						atomic.AddInt32(&cancelled, 1)
					}
				}
			}
		}()
	}
	cancellers.Wait()
	close(release)
	wg.Wait()
	waitFor(t, "全部收工", func() bool { return !h.Busy() })

	if got, rej := atomic.LoadInt32(&accepted), atomic.LoadInt32(&rejected); got != 6 || rej != 18 {
		t.Errorf("六个目标各该只放一单进去：受理 %d、拒 %d，想要 6 与 18", got, rej)
	}
	if got := atomic.LoadInt32(&cancelled); got < 6 {
		t.Errorf("四路并发取消只生效 %d 次，想要至少 6（每单一次）", got)
	}
	seen := map[string]int{}
	for _, tk := range h.Snapshot() {
		if !tk.State.IsFinal() {
			t.Errorf("收工后 %s 档位还是 %s", tk.ID, tk.State)
		}
		// 这六单全都被取消过，而工作体尊重 ctx —— 结局只能是中性档，不许是失败。
		if tk.State != Cancelled {
			t.Errorf("%s 被取消后落到 %s：%s", tk.ID, tk.State, tk.Message())
		}
		if !tk.CancelRequested() {
			t.Errorf("%s 没记取消请求", tk.ID)
		}
		if tk.Message() == "" {
			t.Errorf("%s 没话术", tk.ID)
		}
		if tk.State == Failed && tk.Detail == "" {
			t.Errorf("%s 失败却没原因", tk.ID)
		}
		if tk.State == Succeeded {
			if p, _ := tk.Progress(); p != 100 {
				t.Errorf("%s 成功却没满格：%d", tk.ID, p)
			}
		} else if p, known := tk.Progress(); known && p == 100 {
			t.Errorf("%s 非成功态显示 100%%", tk.ID)
		}
		seen[tk.Target]++
	}
	if len(seen) != 6 {
		t.Errorf("目标数 = %d，想要 6：%v", len(seen), seen)
	}
}

func TestTaskCancelWhileQueuedNeverFakesSuccessOrFailure(t *testing.T) {
	h, _ := newTestHub(t)
	// 取消可能抢在工作体开跑之前 —— 两种结局都得是真话，且不许漏 busy。
	for i := range 40 {
		var started int32
		taken, err := h.Submit(StageStart, fmt.Sprintf("target-%03d", i),
			func(ctx context.Context, report Reporter) error {
				atomic.StoreInt32(&started, 1)
				<-ctx.Done()
				return ctx.Err()
			})
		if err != nil {
			t.Fatalf("受理失败：%v", err)
		}
		if err := h.Cancel(taken.ID); err != nil {
			t.Errorf("取消失败：%v", err)
		}
		fin := waitTerminal(t, h, taken.ID)
		if fin.State == Failed {
			t.Errorf("取消被标成失败：%+v", fin)
		}
		if fin.State == Succeeded && atomic.LoadInt32(&started) == 0 {
			t.Errorf("工作体一行没跑却报成功：%+v", fin)
		}
		if fin.State == Cancelled && !fin.CancelRequested() {
			t.Errorf("标了已取消却没记请求：%+v", fin)
		}
		if fin.State == Cancelled && strings.Contains(fin.Message(), "失败（") {
			t.Errorf("取消的话术混进了失败句式：%q", fin.Message())
		}
	}
	if h.Busy() {
		t.Errorf("抢跑取消漏了 busy")
	}
}
