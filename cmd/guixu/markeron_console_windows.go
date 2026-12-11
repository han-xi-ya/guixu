//go:build windows

package main

// MarkerOn 专属控制台：通用托管页已覆盖装/校验/起/停主进程，
// 这里补两样通用引擎给不了的实证事实（红线逐条对应 旧实现markeron 模块）：
//
//  1. 「切换标注」信使 —— 上游是 Tauri 单实例协议：再拉一个同路径实例，
//     信使把切换交给在场主实例后自退/交接（旧实现instance/messenger.go：
//     只 cmd.Start() 后 Release，**没有** WM_COPYDATA 回执通道）。
//     所以回执只许说「已拉起」（confirmed:false），标注态只有奇偶推算
//     （measured:false），用户直接按全局快捷键会脱同步——界面自曝。
//  2. 「整树强杀」—— MarkerOn 无优雅退出通道（无退出管道、无可投消息窗），
//     旧实现用 JobObject KILL_ON_JOB_CLOSE、grace=0 连 WebView2 子进程一起收
//     （service.go:424）。归墟通用 Stop 只杀主 pid，会漏掉 WebView2 子树；
//     这里按同一口径做身份复核后的整树 TerminateProcess，如实标为强杀。
//
// 外部实例只甄别不接管：拿不到/对不上身份就不动手，只给指引（红线 A4）。

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"

	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/proctree"
	"guixu/internal/spec"
)

const markeronID = spec.AppMarkeron

// markeronToggleOutcome 是一次切换动作能诚实说清的全部事实。
type markeronToggleOutcome struct {
	Note   string
	Anchor bool // 冷启动拿到了「运行但未标注」的推算基准
	Toggle bool // 成功发出一次切换信使（奇偶 +1；绝不等于「标注态已变」）
}

// markeronAct 现采一次实例状态再动作（不吃点按钮时的旧快照）。
func markeronAct() markeronToggleOutcome {
	p := engine.LocalProcess{}
	st, err := p.Presence(markeronID)
	if err != nil {
		return markeronToggleOutcome{Note: "读取实例状态失败，未执行：" + err.Error()}
	}
	if cur, own := markeronCurrent(st); own {
		exe := cur.Process.Path
		if exe == "" {
			return markeronToggleOutcome{Note: "生效实例拿不到可执行路径，不猜路径、未拉起信使"}
		}
		if err := markeronSpawnMessenger(exe); err != nil {
			return markeronToggleOutcome{Note: err.Error()}
		}
		return markeronToggleOutcome{Toggle: true, Note: fmt.Sprintf(
			"已拉起同路径信使（%s）——回执只到「已拉起」为止：切换由上游单实例协议决定，归墟确认不了标注态（confirmed:false）。", filepath.Base(exe))}
	}
	if st.Active == "" {
		return markeronToggleOutcome{Note: "这家还没有生效版本——请先在版本管理安装并设为生效，归墟不代装。"}
	}
	exe, err := markeronExePath(p, st.Active)
	if err != nil {
		return markeronToggleOutcome{Note: err.Error()}
	}
	if !markeronHasOthers(st) {
		if err := p.Start(markeronID, ""); err != nil {
			return markeronToggleOutcome{Note: "冷启动失败：" + err.Error()}
		}
		return markeronToggleOutcome{Anchor: true, Note: "冷启动：已起 MarkerOn（started，仅运行未标注——上游事实，非实测）。再点「切换标注」进入推算。"}
	}
	if err := markeronSpawnMessenger(exe); err != nil {
		return markeronToggleOutcome{Note: err.Error()}
	}
	return markeronToggleOutcome{Note: "检测到归墟落位之外的实例：已拉起自己那份充当信使，切换经上游单实例协议交接给在场实例（confirmed:false）。外部实例只甄别不接管，归墟不动它。"}
}

// markeronSpawnMessenger 照抄 旧实现instance/messenger.go 的拉起纪律：
// Start 后立即 Release——不 Wait（信使最长 8s 接管，等它会拖死这条链路）、
// 不进 Job、不干预窗口（GUI 子系统程序零控制台噪音，保留原版行为）。
func markeronSpawnMessenger(exe string) error {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("拉起切换信使失败: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

// markeronCurrent 找「归墟落位且是生效版本」的那份实例。
func markeronCurrent(st engine.ProcessPresence) (engine.HostedInstance, bool) {
	for _, i := range st.Instances {
		if i.Current && i.Origin == "本地" {
			return i, true
		}
	}
	return engine.HostedInstance{}, false
}

// markeronHasOthers 判「有别处来源的实例在场」——外部与未核实都算在场。
func markeronHasOthers(st engine.ProcessPresence) bool {
	for _, i := range st.Instances {
		if i.Origin != "本地" {
			return true
		}
	}
	return len(st.Instances) > 0
}

// markeronExePath 把生效版本解析成落位内 exe 的绝对路径（读账本，不猜目录）。
func markeronExePath(p engine.LocalProcess, version string) (string, error) {
	s, ok := spec.Get(markeronID)
	if !ok {
		return "", fmt.Errorf("markeron 没有登记 spec")
	}
	root := p.Root()
	book, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return "", err
	}
	dir, err := engine.LocalVersionDir(root, book, markeronID, version)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, s.Process.Exe), nil
}

// markeronControls 是接进托管控制台的专属面板（装配层持有推算账，界面只翻文字）。
func markeronControls(life context.Context, inv *app.Invalidator) func(ui.C) {
	var (
		loaded, refreshing, busy bool
		st                       engine.ProcessPresence
		stErr                    error
		ownKey                   string
		toggles                  int
		anchored                 bool
		note                     = "切换走上游单实例协议信使；归墟收不到回执，标注态永远是推算（measured:false）。"
	)
	refresh := func() {
		if refreshing {
			return
		}
		refreshing = true
		go func() {
			s, err := engine.LocalProcess{}.Presence(markeronID)
			inv.Post(func() {
				refreshing, loaded = false, true
				st, stErr = s, err
				// 实例换了/没了，奇偶账就作废——推算只连续对同一份自有实例成立。
				key := ""
				if cur, own := markeronCurrent(s); own {
					key = fmt.Sprintf("%d@%d", cur.Process.PID, cur.Process.StartedAt.UnixNano())
				}
				if key != ownKey {
					ownKey, toggles, anchored = key, 0, false
				}
			})
		}()
	}
	drawingState := func() string {
		if ownKey == "" {
			if markeronHasOthers(st) {
				return "标注态：归墟落位之外有实例在场——外部实例的标注态不归墟推算"
			}
			return "标注态：没有在跑的实例（按归墟自己的落位查的）"
		}
		switch {
		case anchored && toggles == 0:
			return "标注态：推算为「常规」（measured:false；归墟冷启动后还没发过切换信使）"
		case anchored:
			parity := "常规"
			if toggles%2 == 1 {
				parity = "标注中"
			}
			return fmt.Sprintf("标注态：推算为「%s」（measured:false；自归墟冷启动起发过 %d 次切换信使，按奇偶推算）", parity, toggles)
		default:
			return fmt.Sprintf("标注态：绝对态不可知——本轮发过 %d 次切换信使，但没赶上冷启动基准，只有相对翻转（measured:false）", toggles)
		}
	}
	return func(c ui.C) {
		if !loaded {
			refresh()
		}
		cur, own := markeronCurrent(st)
		managementSection(c, "MarkerOn 标注开关与整树停止", func() {
			ui.Wrap(c, drawingState())
			ui.Wrap(c, "失同步说明：这是 toggle 奇偶推算，不是实测——直接按 MarkerOn 的全局快捷键、从别处启动实例、或实例交接，都会让推算与真标注态脱节。")
			if stErr != nil {
				ui.Wrap(c, "读取实例状态失败："+stErr.Error())
			}
			if ui.Button(c.Key("markeron-toggle"), "发送切换标注信使").
				Disabled(busy || life.Err() != nil).Clicked() {
				busy = true
				go func() {
					out := markeronAct()
					inv.Post(func() {
						busy = false
						note = out.Note
						if out.Anchor {
							anchored, toggles = true, 0
						}
						if out.Toggle {
							toggles++
						}
						refresh()
					})
				}()
			}
			if own {
				if ui.Button(c.Key("markeron-kill"), "整树强杀停止（含 WebView2 子进程）").
					Disabled(busy || life.Err() != nil).Clicked() {
					busy = true
					target := cur.Process
					go func() {
						killed, failures, err := proctree.KillTree(target)
						inv.Post(func() {
							busy = false
							switch {
							case err != nil:
								note = "未强杀：" + err.Error()
							default:
								note = fmt.Sprintf(
									"已强杀：整树结束 %d 个进程（grace=0，无优雅通道，未保存的标注可能丢失）。%s",
									killed, strings.Join(failures, "；"))
								if len(failures) > 0 {
									note += " —— 以上进程没杀掉，如实报，不折成成功。"
								}
							}
							refresh()
						})
					}()
				}
				ui.Wrap(c, "通用控制台的「停止」只结束主进程；Tauri 的 WebView2 子进程会留在场上，彻底收口用这颗钮（强杀）。")
			} else if markeronHasOthers(st) {
				ui.Wrap(c, "在场实例不在归墟落位身份内：归墟只甄别不接管，不会强杀别人的进程——请从启动它的那一侧退出。")
			}
			if ui.Button(c.Key("markeron-refresh"), "重读实例状态").Outline().Disabled(refreshing).Clicked() {
				refresh()
			}
			if note != "" {
				ui.Wrap(c, note)
			}
		})
	}
}
