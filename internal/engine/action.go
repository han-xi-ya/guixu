package engine

import (
	"fmt"
	"strings"
	"time"

	"guixu/internal/platform/windows/msgwin"
	"guixu/internal/spec"
)

// 动作执行的结果分档 —— **三种"没成功"必须分开**（红线 A2）。
//
// 把它们折成一句"操作失败"，机主就不知道是该启动软件、该提权、还是等一等。
type ActionOutcome string

const (
	// ActionDelivered 是**外部证实**的成功：复探窗真的出现了。
	ActionDelivered ActionOutcome = "delivered"
	// ActionUnprovable 是无判据的动作：投递出去了，但没有窗可证，只能尽力而为。
	ActionUnprovable ActionOutcome = "unprovable"
	// ActionNotRunning 是目标实例不在场（连消息窗都没有）。
	ActionNotRunning ActionOutcome = "not-running"
	// ActionProofTimeout 是投递成功但复探窗没出现 —— UIPI 静默丢弃或上游吞命令。
	ActionProofTimeout ActionOutcome = "proof-timeout"
	// ActionNoSuchAction 是 spec 里没声明这个动词（界面就不该画这颗钮）。
	ActionNoSuchAction ActionOutcome = "no-such-action"
)

// ActionResult 是一次动作执行的可观测结果。
type ActionResult struct {
	// Outcome 是结果分档，调用方按它决定话术与下一步。
	Outcome ActionOutcome
	// Label 是动作名（给人看）。
	Label string
	// Detail 是补充说明（为什么没成功、该怎么做）。
	Detail string
}

// OK 表示这一档算成功（已送达 / 无法证实但已尽力投递）。
func (o ActionOutcome) OK() bool {
	return o == ActionDelivered || o == ActionUnprovable
}

// OK 表示这次动作算成功。
func (r ActionResult) OK() bool {
	return r.Outcome.OK()
}

// String 给界面直接用的一行话。
func (r ActionResult) String() string {
	if r.Detail == "" {
		return string(r.Outcome)
	}
	return string(r.Outcome) + "：" + r.Detail
}

// 复探参数（包级变量，判据里可压缩超时）。
var (
	messageWindowWait = 3 * time.Second
	proofWait         = 3 * time.Second
)

// RunAction 按 spec 里的动作数据执行一个动词。
//
// **引擎不认识任何具体软件、命令号、窗口类名** —— 全从 spec.Action 读。
// 这正是"加一家只填数据"在动作面上的兑现。
//
// pid==0 表示不限属主：外部实例也能接命令（spec 的 ExternalInstances 位）。
// 传入非零 pid 则只投给那一个实例。
func RunAction(s spec.Spec, verb string, pid uint32) ActionResult {
	a, ok := actionByVerb(s, verb)
	if !ok {
		return ActionResult{Outcome: ActionNoSuchAction, Label: verb,
			Detail: "这家软件没声明这个动作（界面不该画这颗钮）"}
	}

	// ① 找消息窗：找不到 = 实例不在场，明确报，不许"投递成功"。
	hwnd := msgwin.WaitForClass(s.Process.WindowClass, pid, messageWindowWait)
	if hwnd == 0 {
		return ActionResult{Outcome: ActionNotRunning, Label: a.Label,
			Detail: "没有找到正在运行的实例（连消息窗都不在），先启动它再试"}
	}

	// ② 投递 WM_COMMAND。返回值只证明入队，UIPI 丢弃照样 true。
	if !msgwin.Post(hwnd, msgwin.WMCommand, uintptr(a.CommandID)) {
		return ActionResult{Outcome: ActionNotRunning, Label: a.Label,
			Detail: "消息窗在，但投递失败（实例可能正在退出）"}
	}

	// ③ 没有复探判据的动作：诚实标"无法证实"，不冒充成功。
	if a.ProofClass == "" {
		return ActionResult{Outcome: ActionUnprovable, Label: a.Label,
			Detail: "已尽力投递，但这家的这个动作没有可回读的窗，确认不了是否生效"}
	}

	// ④ **以外部事实为判据**：复探窗出现才算送达。
	proofHwnd := msgwin.WaitForClass(a.ProofClass, pid, proofWait)
	if proofHwnd == 0 {
		return ActionResult{Outcome: ActionProofTimeout, Label: a.Label,
			Detail: fmt.Sprintf("消息投出去了，但 %d 秒内没等到 %q 出现 —— 可能是权限不同（UIPI 静默丢弃），试试以管理员身份重启归墟",
				int(proofWait.Seconds()), a.ProofClass)}
	}

	// ⑤ 只对声明了 FocusProof 的动作置前（截图没有"可聚焦主窗"概念）。
	focused := false
	if a.FocusProof {
		focused = msgwin.Focus(proofHwnd)
	}
	detail := "已确认生效（复探窗已出现）"
	if a.FocusProof {
		if focused {
			detail += "，已置前"
		} else {
			detail += "，但未能置前（请在任务栏查看）"
		}
	}
	return ActionResult{Outcome: ActionDelivered, Label: a.Label, Detail: detail}
}

// ActionByVerb 从 spec 数据里查动作（纯查表，软件差异不进引擎）。
// 导出给装配层（轮盘/托盘）复用，避免"引擎一套查法、界面另一套查法"。
func ActionByVerb(s spec.Spec, verb string) (spec.Action, bool) {
	for _, a := range s.Actions {
		if strings.EqualFold(a.Verb, verb) {
			return a, true
		}
	}
	return spec.Action{}, false
}

// actionByVerb 是引擎内部的别名，保持既有调用点不变。
func actionByVerb(s spec.Spec, verb string) (spec.Action, bool) {
	return ActionByVerb(s, verb)
}

// SpecSupportsAction 判断某家是否声明了某动作（界面据此不画空钮）。
func SpecSupportsAction(s spec.Spec, verb string) bool {
	_, ok := actionByVerb(s, verb)
	return ok
}

// ActionHint 给界面的一句话提示：这家有哪些动作可用。
// 空清单时明说"没有可编程动作"，不让界面画一片空白让人猜。
func ActionHint(s spec.Spec) string {
	if len(s.Actions) == 0 {
		return "这家没有声明可编程动作"
	}
	var parts []string
	for _, a := range s.Actions {
		parts = append(parts, a.Label)
	}
	return strings.Join(parts, " / ")
}
