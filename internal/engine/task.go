package engine

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 本文件是**任务层**：把"点一颗钮之后正在发生什么"变成可轮询、可取消、说得清的话。
//
// # 为什么要有这一层（前端对齐清单 P0-3 / 刀 3）
//
// 装机、拉版本、启停现在都是**同步阻塞调用**：屏上不知道在发生什么，
// 同一个目标连点两颗钮没人拦，跑到一半想停没有出口，停了也不说是不是失败。
// 这一层只管四件事，别的（真去装、真去停）一概不碰：
//
//	① 一目标一单：同一个 target 同时只许有一单，第二单当场拒，并说清已有谁在跑；
//	② 状态机五档：排队 / 进行中 / 完成 / 失败 / 已取消 —— **没有实现面的档一概不设**
//	   （"quitting" 那种幻影档是自己骗自己，前端对齐清单 §4 第 6 条）；
//	③ 进度口径：运行中封顶 99，只有真成功才 100；没有进度事件源就明说"不知道"，
//	   不许界面造进度；
//	④ 取消的诚实：区分「取消生效点」与「不可取消段」，后者只能说
//	   "已请求取消：等当前这一段收手"，不许谎称已取消（红线 A5）。
//
// # 分工
//
// 界面只读 `Snapshot()` 发出去的**值副本**（无锁、无共享可变数据），写口子只有
// Submit / Cancel 两个。本层不 import ui，也不被 host.go 依赖 —— 谁在什么时候提交
// 哪一单，是装配层的事（接线由主任务做）。

// ---------------------------------------------------------------- 状态机 ----

// TaskState 是一单任务所处的档。零值是 Queued。
type TaskState int

const (
	// Queued 是已受理（名额已占）但工作体还没开跑。
	Queued TaskState = iota
	// Running 是工作体在跑。
	Running
	// Succeeded 是活干完了 —— **唯一能显示 100% 的档**。
	Succeeded
	// Failed 是干砸了 —— 必须带原因，不许空着。
	Failed
	// Cancelled 是取消生效、活儿中途停了 —— **中性档，不是失败**。
	Cancelled
)

// String 直接给人看（界面不许自己拼状态词，口径只在这里一处）。
func (s TaskState) String() string {
	switch s {
	case Queued:
		return "排队中"
	case Running:
		return "进行中"
	case Succeeded:
		return "完成"
	case Failed:
		return "失败"
	case Cancelled:
		return "已取消"
	}
	// 走到这里说明有人塞进来一个状态机里没有的档 —— 直说读不懂，不许冒充某一档。
	return "无法判定（档位取值 " + strconv.Itoa(int(s)) + " 不在任务状态机里）"
}

// Terminal 报告这一档是不是终态。终态必解除 busy（见 Hub.Busy）。
func (s TaskState) IsFinal() bool {
	return s == Succeeded || s == Failed || s == Cancelled
}

// ---------------------------------------------------------------- 阶段词表 ----

// Stage 是阶段词 —— 屏上"{动作}中…"里那个动作。
//
// **词表是唯一来源**：取值只能是下面八枚之一，词表外的一律拒收（Submit 当场报错）。
// 闸装在后端而不是靠界面自觉，是因为凭空多出一个"准备中…"屏上一样好看，
// 实现里却没有这一档 —— 幻影阶段与幻影状态是同一种谎。
type Stage string

const (
	StageRefresh    Stage = "刷新状态"
	StageFetchVer   Stage = "拉取版本"
	StageInstall    Stage = "安装"
	StageUninstall  Stage = "卸载"
	StageStart      Stage = "启动"
	StageStop       Stage = "停止"
	StageWake       Stage = "唤窗"
	StagePurgeCache Stage = "删除安装包缓存"
)

// stageTable 是词表本体（顺序 = 常规阅读顺序）。加一档 = 加一个真做出来的阶段。
var stageTable = []Stage{
	StageRefresh, StageFetchVer, StageInstall, StageUninstall,
	StageStart, StageStop, StageWake, StagePurgeCache,
}

// stageIndex 是查表用的索引（词表只有八枚，一次建好即可，包内只读）。
var stageIndex = func() map[Stage]bool {
	m := make(map[Stage]bool, len(stageTable))
	for _, k := range stageTable {
		m[k] = true
	}
	return m
}()

// Valid 报告这枚阶段词在不在词表里。
func (k Stage) Valid() bool { return stageIndex[k] }

// String 就是词本身。
func (k Stage) String() string { return string(k) }

// Stages 返回词表副本（判据与文档用；界面画图仍只许用 Submit 传进来的那枚）。
func Stages() []Stage { return append([]Stage(nil), stageTable...) }

// ------------------------------------------------------------------ 哨兵错误 ----

var (
	// ErrTargetBusy 是"这一家已经有单在跑"（错误正文带着是谁）。
	ErrTargetBusy = errors.New("这一家已经有任务在跑")
	// ErrBadStage 是阶段词不在词表里。
	ErrBadStage = errors.New("阶段词不在词表里")
	// ErrTaskGone 是台账上查不到这个编号。
	ErrTaskGone = errors.New("任务不在台账上")
	// ErrTaskDone 是这单已经收工，取消无从生效。
	ErrTaskDone = errors.New("任务已经收工")
	// ErrCancelDeferred 是取消请求记下了，但当前这一段收不了手。
	ErrCancelDeferred = errors.New("取消要等当前这一段收手")
)

// deferredPhrase 是"不可取消段"的唯一话术（Cancel 的返回值与运行中消息共用，
// 免得两处措辞不一致被读成两件事）。
const deferredPhrase = "已请求取消：等当前这一段收手"

// ErrWorkCanceled 是工作体"因取消而收手"该回的错误。
//
// 为什么要一个哨兵：只有"确实是取消拦下的"才许标成中性档。工作体回吐
// ctx.Err()（context.Canceled）或包一层这个哨兵都算；回别的错就是失败 ——
// 取消请求不许替真失败遮羞（把摘要不符演成"已取消"是同一种谎）。
var ErrWorkCanceled = errors.New("按取消请求收手")

// errNotStarted 是"排队期间就被取消了"，工作体一行都没跑。
var errNotStarted = errors.New("排队期间取消，工作体没开跑")

// stoppedByCancel 报告这个错是不是取消引起的。
func stoppedByCancel(err error) bool {
	return errors.Is(err, context.Canceled) ||
		errors.Is(err, ErrWorkCanceled) ||
		errors.Is(err, errNotStarted)
}

// TargetBusyError 是拒单回执：说清已有谁在跑、跑了多久、该怎么办。
type TargetBusyError struct {
	Target  string
	Kind    Stage
	ID      string
	Elapsed time.Duration
}

func (e *TargetBusyError) Error() string {
	return fmt.Sprintf("%s 上已经有一单「%s」（编号 %s，跑了 %s）—— 同一目标同时只许一单，"+
		"先等它收工，或取消它（Cancel(%q)）",
		e.Target, e.Kind.String()+"中…", e.ID, humanDur(e.Elapsed), e.ID)
}

// Unwrap 让 errors.Is(err, ErrTargetBusy) 成立（界面按它决定是红字还是"稍等"）。
func (e *TargetBusyError) Unwrap() error { return ErrTargetBusy }

// ------------------------------------------------------------------ 工作体 ----

// Reporter 是工作体往上报进度的口子：done 是已完成量，total 是总量，
// 两者同单位（字节、条数、文件数都行）—— 本层不认识单位，只认比值。
//
// total<=0 表示这一路没有可知的总量：Task.Progress 会回 known=false，
// 界面就不许画百分比（没有进度事件源就登记缺口，不许造进度）。
type Reporter func(done, total int64)

// Work 是一单任务的正文。
//
// 三条约定都是取消面要用的：
//   - 每做完一段先看一眼 ctx.Err()：非 nil 就收手，并把 **ctx.Err() 原样回吐**
//     （或包一层 ErrWorkCanceled）—— 这一单才会标成 Cancelled；
//   - 回别的错就是失败，取消请求不替真失败遮羞；正常干完回 nil 才是成功；
//   - 真停不下来的那几行（落位改名、发出去就回不来的 Win32 调用）用 RunUncancellable
//     圈出来，屏上的「取消」才不会对着一个收不了手的段撒谎。
type Work func(ctx context.Context, report Reporter) error

// -------------------------------------------------------------------- Task ----

// Task 是一单任务的**只读快照**。
//
// 值语义：Snapshot 发出去的就是副本，界面怎么读都不跟工作体抢锁。
// 数字只在这里算一次（Progress / Message），界面不许自己拼。
type Task struct {
	// ID 是台账编号（Cancel 用它）。
	ID string
	// Kind 是阶段词（词表内的一枚）。
	Kind Stage
	// Target 是哪个目标（通常是一家软件的 id）。
	Target string
	// State 是档位。
	State TaskState
	// Detail 是人话补充：失败原因、崩了的原因、收手时报的原因。
	Detail string
	// Elapsed 是已耗时（活任务 = 截至快照时刻；终态 = 收工时刻）。
	Elapsed time.Duration

	// 下面是内部读数，不对外暴露原始值（五枚）：
	// 界面要百分比就调 Progress，要话术就调 Message，
	// 要判断钮还该不该画就调 CancelRequested / InUncancellable。
	done      int64
	total     int64
	reported  bool
	blocked   bool
	cancelReq bool
}

// Progress 给界面画进度：百分比 + 这个百分比到底知不知道。
//
// 三条口径（都是防谎）：
//   - known=false：**这一路没有进度事件源**（或总量未知），界面画不确定的指示条，
//     不许拿 0% 演"刚开始"、更不许演"已是最新"；
//   - 非成功态封顶 99：done==total 而状态还在 Running，说明落位/收尾还没完，
//     说 100% 就是骗人（旧实现同口径：下载封顶 99、done 恒 100）；
//   - 只有 Succeeded 才 100，而且这个 100 来自状态本身，不来自进度事件。
func (t Task) Progress() (percent int, known bool) {
	if t.State == Succeeded {
		return 100, true
	}
	if !t.reported || t.total <= 0 {
		return 0, false
	}
	p := int(float64(t.done) * 100 / float64(t.total))
	if p > 99 {
		p = 99 // 包括 done>total（事件源报乱了）与"跑完但没收尾"两种
	}
	if p < 0 {
		p = 0
	}
	return p, true
}

// CancelRequested 报告有没有对这一单发过取消请求（发过就别再画一颗「取消」让人重复点）。
func (t Task) CancelRequested() bool { return t.cancelReq }

// InUncancellable 报告快照那一刻这一单是不是处在不可取消段（界面据此明写
// "这一路不可取消"，而不是给一个点了不生效的钮 —— 红线 A5）。
func (t Task) InUncancellable() bool { return t.blocked }

// Message 是这一单的一句话现状（界面直接画，不许自己拼状态词）。
//
// 注意 Failed 与 Cancelled 的话术**永不互混**：取消不是失败，
// 失败必须带原因；成功也要说清取消到底赶上了没有。
func (t Task) Message() string {
	switch t.State {
	case Queued:
		return fmt.Sprintf("%s排队中（%s，编号 %s）", t.Kind, t.Target, t.ID)
	case Running:
		line := t.Kind.String() + "中…"
		if p, ok := t.Progress(); ok {
			line += fmt.Sprintf(" %d%%", p)
		}
		if t.cancelReq {
			line += "（" + deferredPhrase + "）"
		}
		return line
	case Succeeded:
		line := fmt.Sprintf("%s完成（%s），耗时 %s", t.Kind, t.Target, humanDur(t.Elapsed))
		if t.cancelReq {
			line += "（取消没赶上：活儿已经干完了）"
		}
		return line
	case Failed:
		line := fmt.Sprintf("%s失败（%s）：%s", t.Kind, t.Target, t.reason())
		if t.cancelReq {
			// 按过取消但不是取消拦下的 —— 这话必须说全，不然读成"取消成功了"。
			line += "（其间按过取消，但拦下它的是上面这个原因）"
		}
		return line
	case Cancelled:
		line := fmt.Sprintf("已取消：%s没做完就停了（%s，不是失败）", t.Kind, t.Target)
		if t.Detail != "" {
			line += "；收手时工作体报：" + t.Detail
		}
		return line
	}
	return t.State.String() + "（" + t.Target + "）"
}

// reason 是失败原因，**绝不为空**（空原因等于"失败了但我不说为什么"）。
func (t Task) reason() string {
	if strings.TrimSpace(t.Detail) == "" {
		return "工作体没给原因（这一单的实现漏了返回错误，是实现的缺陷）"
	}
	return t.Detail
}

// --------------------------------------------------------------------- Hub ----

// Hub 是任务台账（并发安全；零值可用，NewHub 只是把 map 建好）。
//
// busy 的口径在这里是**结构性**成立的：running 这张表只装非终态的单，
// 收工那一步（settle）把它摘出去，而进度上报只认在册且未收工的单，
// 所以"终态必解除 busy""迟到的进度不许把 busy 重新置真"都不靠调用方自觉。
type Hub struct {
	// Now 注入时钟（判据要确定性）；nil = time.Now。**构造后不许再改**。
	Now func() time.Time

	mu      sync.Mutex
	seq     int
	running map[string]*entry // key = target：一目标一单的闸就在这
	all     []*entry          // 提交顺序（旧→新），终态的只留最近 finishedKeep 单
}

// finishedKeep 是收工记录保留的上限（界面每帧轮询 Snapshot，
// 无上限的历史就是内存漏勺；"失败红行驻留"要的是最近一单，不是全部历史）。
const finishedKeep = 64

// NewHub 造一台空台账。
func NewHub() *Hub { return &Hub{running: map[string]*entry{}} }

// entry 是台账内部的可变记录（字段全部由 h.mu 保护）。
type entry struct {
	hub    *Hub
	id     string
	kind   Stage
	target string

	state     TaskState
	done      int64
	total     int64
	reported  bool
	guard     int // >0 = 正处在不可取消段
	cancelReq bool
	detail    string
	start     time.Time
	end       time.Time
	cancel    context.CancelFunc
}

// Submit 受理一单：占名额、开上下文、把 fn 丢给一个 goroutine，立刻返回快照。
//
// 返回的是**受理那一刻**的快照（State=Queued），编号可以直接拿去 Cancel；
// 之后的现状一律走 Snapshot / Current —— 别攥着这个指针读进度（它是副本，不会自己变）。
//
// 四种拒单都在占用名额**之前**或同一步内说清，所以任何一条都不会留下 busy：
// 阶段词不在词表 / 目标空着 / 没有工作体 / 这一家已经有单在跑。
func (h *Hub) Submit(kind Stage, target string, fn Work) (*Task, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w：「%s」不是阶段词（只能用：%s）—— 界面不许自己造词",
			ErrBadStage, string(kind), strings.Join(stageWords(), " / "))
	}
	if strings.TrimSpace(target) == "" {
		return nil, errors.New("提交任务要有目标：一目标一单的闸靠它，target 不许空着")
	}
	if fn == nil {
		return nil, fmt.Errorf("%s %s：没有工作体（fn 是 nil），这一单没投出去", kind, target)
	}

	h.mu.Lock()
	if h.running == nil {
		h.running = map[string]*entry{}
	}
	if cur, ok := h.running[target]; ok {
		who := &TargetBusyError{
			Target: target, Kind: cur.kind, ID: cur.id,
			Elapsed: h.now().Sub(cur.start),
		}
		h.mu.Unlock()
		return nil, who
	}
	h.seq++
	e := &entry{
		hub:    h,
		id:     "t" + strconv.Itoa(h.seq),
		kind:   kind,
		target: target,
		state:  Queued,
		start:  h.now(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	ctx = context.WithValue(ctx, entryKey{}, e)
	e.cancel = cancel
	h.running[target] = e
	h.all = append(h.all, e)
	snap := e.snapshot(h.now())
	h.mu.Unlock()

	go h.run(ctx, e, fn)
	return &snap, nil
}

// Cancel 请求取消一单。四种回答，措辞各不相同（前两种都不许说成"已取消"）：
//
//   - nil：取消请求已经送到工作体的生效点（ctx 已关），这单会在它收手那一刻标成 Cancelled；
//   - ErrCancelDeferred：这一单正处在**不可取消段** —— 请求记下了，但这段停不下来，
//     回话就是"已请求取消：等当前这一段收手"；
//   - ErrTaskGone：编号不在台账上（多半是收工太久被清出历史）；
//   - ErrTaskDone：这单已经收工，取消对它没用。
//
// 取消**不看 busy，也不受 busy 阻拦**（界面那颗钮原位替换，见 P0-3）。
func (h *Hub) Cancel(id string) error {
	h.mu.Lock()
	e := h.locateLocked(id)
	if e == nil {
		h.mu.Unlock()
		return fmt.Errorf("%w：编号 %s 查不到（台账只留最近 %d 单收工的记录）",
			ErrTaskGone, id, finishedKeep)
	}
	kind, target, state := e.kind, e.target, e.state
	if state.IsFinal() {
		h.mu.Unlock()
		return fmt.Errorf("%w：%s %s 已经收工（%s），取消对它没用", ErrTaskDone, kind, target, state)
	}
	e.cancelReq = true
	blocked := e.guard > 0
	cancel := e.cancel
	h.mu.Unlock()

	if cancel != nil {
		cancel() // 生效点在锁外触发：工作体可能在等一把要过这把锁的东西
	}
	if blocked {
		return fmt.Errorf("%w：%s —— %s 正处在收不了手的一段（编号 %s）",
			ErrCancelDeferred, deferredPhrase, kind, id)
	}
	return nil
}

// Busy 报告有没有还没收工的单（界面据此锁住同类钮，但**不锁取消**）。
func (h *Hub) Busy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.running) > 0
}

// Current 查某个目标手上现在有没有活（界面据此把那颗动作钮原位替换成「取消」，
// 不必每帧遍历整张 Snapshot）。
func (h *Hub) Current(target string) (Task, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.running[target]
	if !ok {
		return Task{}, false
	}
	return e.snapshot(h.now()), true
}

// Snapshot 给界面轮询：按提交顺序（旧→新）的只读副本，含最近收工的那几单
// （失败的红行要驻留，不能一刷新就没）。
func (h *Hub) Snapshot() []Task {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Task, 0, len(h.all))
	now := h.now()
	for _, e := range h.all {
		out = append(out, e.snapshot(now))
	}
	return out
}

// ------------------------------------------------------------ 内部实现 ----

// entryKey 是把台账记录挂在工作体 ctx 上的键（RunUncancellable 靠它找到该记哪一单）。
type entryKey struct{}

// RunUncancellable 在工作体里圈出一段"停不下来"的活（原子改名、写账、
// 已经发出去的非取消型调用…）。圈里期间 Cancel 只会回 deferredPhrase，
// 不会谎称已取消 —— 这就是红线 A5 在引擎侧的落点。
//
// 嵌套计数正确（进出各一次）；panic 也会解圈（defer 走完才上抛）。
// ctx 不是本层派出来的（装配层忘了往下传）时，等同直接跑 fn ——
// 只是这一单就没有"这一段收不了手"的记录可给了。
func RunUncancellable(ctx context.Context, fn func() error) error {
	if fn == nil {
		return nil
	}
	e := entryOf(ctx)
	if e == nil {
		return fn() // 裸 ctx：没有记录可圈，等同直接跑
	}
	h := e.hub
	h.mu.Lock()
	e.guard++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		e.guard--
		h.mu.Unlock()
	}()
	return fn()
}

// entryOf 从 ctx 取回台账记录。
func entryOf(ctx context.Context) *entry {
	if ctx == nil {
		return nil
	}
	e, _ := ctx.Value(entryKey{}).(*entry)
	return e
}

// run 是一单的一生：进 Running → 跑工作体 → 定档 → 解除 busy。
func (h *Hub) run(ctx context.Context, e *entry, fn Work) {
	err, panicked := h.invoke(ctx, e, fn)
	h.settle(e, err, panicked)
}

// invoke 把工作体跑掉，把"崩了"折成错误（带 panic 现场），保证 markRunning 之后
// 无论正常返回还是炸在半路，都一定有 settle 收尾 —— 绝不漏一个永远 busy 的档。
func (h *Hub) invoke(ctx context.Context, e *entry, fn Work) (err error, panicked bool) {
	defer func() {
		if p := recover(); p != nil {
			panicked = true
			err = fmt.Errorf("工作体崩了：%v", p)
		}
	}()
	if ctx.Err() != nil {
		// 排队期间就被取消了：一行都不必跑。
		return errNotStarted, false
	}
	h.mark(e, Running)
	err = fn(ctx, func(done, total int64) { h.report(e, done, total) })
	return err, panicked
}

// mark 改档（只在非终态之间改；终态一旦被后来的调用改写就是谎）。
func (h *Hub) mark(e *entry, to TaskState) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.state.IsFinal() {
		return
	}
	e.state = to
}

// report 收进度。
//
// **终态之后一律丢弃**：迟到的进度既不许把已完成的任务改回"进行中"，
// 也不许把 busy 重新置真（旧实现档案 #13 的同型坑：收尾事件晚到一帧，屏就自己锁死）。
func (h *Hub) report(e *entry, done, total int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.state.IsFinal() {
		return
	}
	if done < 0 {
		done = 0
	}
	if total < 0 {
		total = 0
	}
	e.reported = true
	e.done, e.total = done, total
}

// settle 定档并解除 busy。**任何一条出口都必须走到这里**。
func (h *Hub) settle(e *entry, err error, panicked bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.state.IsFinal() {
		return // 已经定过档（不该发生，但绝不重写终态）
	}
	e.end = h.now()
	e.releaseCtxLocked()
	switch {
	case panicked:
		e.state = Failed
		e.detail = errText(err)
	case err == nil:
		e.state = Succeeded
	case stoppedByCancel(err) && e.cancelReq:
		// 取消不算失败（中性档）：只有"确实是取消拦下的"才走这一档。
		e.state = Cancelled
		e.detail = errText(err)
	default:
		// 有取消请求但错不是取消引起的 → 仍是失败，原因照写（红线 A1）。
		e.state = Failed
		e.detail = errText(err)
	}
	delete(h.running, e.target)
	// 收工这一步顺手裁历史：界面无条件轮询 Snapshot，
	// 不裁就是每帧多扛一条僵尸记录（终态只留最近 finishedKeep 单）。
	h.pruneLocked()
}

// releaseCtxLocked 释放上下文（工作体已返回，留着只会多一个 cancel 引用）。
// 调用 cancel 只是关掉一个 channel，不回调本层，持锁调用安全。
func (e *entry) releaseCtxLocked() {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
}

// locateLocked 按编号查记录（调用方必须持锁）。
func (h *Hub) locateLocked(id string) *entry {
	if id == "" {
		return nil
	}
	for i := len(h.all) - 1; i >= 0; i-- {
		if h.all[i].id == id {
			return h.all[i]
		}
	}
	return nil
}

// pruneLocked 裁掉超额的历史，只留最近 finishedKeep 单收工的（调用方必须持锁）。
// 在跑的单永远留 —— 它们靠 running 表活着，裁了就把闸裁没了。
func (h *Hub) pruneLocked() {
	finished := 0
	for _, e := range h.all {
		if e.state.IsFinal() {
			finished++
		}
	}
	excess := finished - finishedKeep
	if excess <= 0 {
		return
	}
	out := h.all[:0]
	for _, e := range h.all {
		if excess > 0 && e.state.IsFinal() {
			excess--
			continue
		}
		out = append(out, e)
	}
	h.all = out
}

// snapshot 造只读副本（调用方必须持锁）。
func (e *entry) snapshot(at time.Time) Task {
	t := Task{
		ID:        e.id,
		Kind:      e.kind,
		Target:    e.target,
		State:     e.state,
		Detail:    e.detail,
		done:      e.done,
		total:     e.total,
		reported:  e.reported,
		blocked:   e.guard > 0,
		cancelReq: e.cancelReq,
	}
	end := e.end
	if end.IsZero() {
		end = at
	}
	if d := end.Sub(e.start); d > 0 {
		t.Elapsed = d
	}
	return t
}

// now 取时钟（判据里注入假时钟，真机走 time.Now）。
func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// stageWords 把词表摊成字符串（报错正文用）。
func stageWords() []string {
	out := make([]string, 0, len(stageTable))
	for _, k := range stageTable {
		out = append(out, string(k))
	}
	return out
}

// errText 把错误折成人话，nil 就明说没有。
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// humanDur 把时长折成人话（口径只在后端一处，界面不许自己拼数字）。
func humanDur(d time.Duration) string {
	if d <= 0 {
		return "0 毫秒"
	}
	switch {
	case d < time.Second:
		return fmt.Sprintf("%d 毫秒", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1f 秒", d.Seconds())
	default:
		return fmt.Sprintf("%d 分 %02d 秒", int64(d.Minutes()), int64(d.Seconds())%60)
	}
}
