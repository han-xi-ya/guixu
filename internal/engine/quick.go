package engine

import (
	"fmt"
	"path/filepath"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
)

// Trigger 执行一家软件声明的一个动作，是"界面/轮盘/热键点一下"的统一入口。
//
// 与 RunAction 的分工：RunAction 只做"往已在场的消息窗投命令并以复探为准"；
// Trigger 在它之上补两件真实需求：
//
//  1. **命令行型动作**（Action.LaunchArgs 非空）：这家根本不吃 WM_COMMAND，
//     唯一可编程入口是带参数启动自己的 exe（实证：sniplite 只认 `sniplite capture`，
//     其 CLI 自带转发与冷启动）。
//  2. **冷启动重试**（WM_COMMAND 型）：实例不在场时先按归墟的落位把它起起来，
//     再投一次 —— 机主要的是"点一下就有结果"，不是"先去找启动按钮"。
//     起不来或起了仍等不到窗，如实报，不演成功（红线 A2）。
func (p LocalProcess) Trigger(s spec.Spec, verb string, pid uint32) ActionResult {
	a, ok := actionByVerb(s, verb)
	if !ok {
		return ActionResult{Outcome: ActionNoSuchAction, Label: verb,
			Detail: "这家软件没声明这个动作（界面不该画这颗钮）"}
	}
	if len(a.LaunchArgs) != 0 {
		return p.triggerByLaunch(s, a)
	}
	r := RunAction(s, verb, pid)
	if r.Outcome != ActionNotRunning {
		return r
	}
	if err := p.Start(s.ID, ""); err != nil {
		r.Detail = fmt.Sprintf("%s；就地启动也没成：%v", r.Detail, err)
		return r
	}
	// 冷启动成功 ≠ 消息窗已注册；RunAction 内部按类名轮询等待，等不到照实报。
	second := RunAction(s, verb, 0)
	switch {
	case second.OK():
		second.Detail = "实例原本不在场，已就地启动并确认生效（" + second.Detail + "）"
	default:
		// 已经真的起了进程，就不能再说"先启动它再试"——那是把做过的事抹掉。
		second.Detail = fmt.Sprintf("已就地启动 %s，但 %d 秒内没等到它的消息窗（%s）",
			s.NameCN, int(messageWindowWait.Seconds()), s.Process.WindowClass)
	}
	return second
}

// triggerByLaunch 用"带参数启动本家 exe"完成一个动作。送达与否由上游自己定：
// 这类 CLI 通常自带转发与回执，但归墟拿不到可回读的窗 ⇒ 只能标 unprovable。
func (p LocalProcess) triggerByLaunch(s spec.Spec, a spec.Action) ActionResult {
	v, err := p.ActiveVersion(s.ID)
	if err != nil {
		return ActionResult{Outcome: ActionNotRunning, Label: a.Label, Detail: err.Error()}
	}
	exe, err := p.exePath(s, v)
	if err != nil {
		return ActionResult{Outcome: ActionNotRunning, Label: a.Label, Detail: err.Error()}
	}
	if _, err := procexec.Start(exe, procexec.Options{
		WorkDir: filepath.Dir(exe),
		Args:    a.LaunchArgs,
		Elevate: s.Quirks.Elevate,
	}); err != nil {
		return ActionResult{Outcome: ActionNotRunning, Label: a.Label,
			Detail: fmt.Sprintf("发起 %s 失败：%v", a.Label, err)}
	}
	return ActionResult{Outcome: ActionUnprovable, Label: a.Label,
		Detail: fmt.Sprintf("已按命令行发起%s（这家没有可回读的窗，确认不了是否生效）", a.Label)}
}
