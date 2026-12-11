package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/sysdir"
)

// Keep ownership as an open socket, not a port-number ledger: a port can be
// reused by another application, even with the exact same destination.
type wslPortSpec struct {
	distro      string
	host, guest uint16
}

func (p wslPortSpec) String() string {
	return fmt.Sprintf("127.0.0.1:%d → %s 内的 127.0.0.1:%d（TCP）", p.host, p.distro, p.guest)
}

func wslPortNumber(s string) (uint16, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil || n == 0 {
		return 0, errors.New("端口必须在 1 至 65535 之间")
	}
	return uint16(n), nil
}

func wslPortCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	dir, err := sysdir.System()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "wsl.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

func wslPortDistros(ctx context.Context) ([]string, error) {
	cmd, err := wslPortCommand(ctx, "--list", "--running", "--quiet")
	if err != nil {
		return nil, err
	}
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("无法读取正在运行的 WSL 发行版：%w", err)
	}
	s := string(b)
	if bytes.IndexByte(b, 0) >= 0 || bytes.HasPrefix(b, []byte{0xff, 0xfe}) {
		if len(b)%2 != 0 {
			return nil, errors.New("WSL 清单编码不完整")
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		s = string(utf16.Decode(u))
	}
	var out []string
	for _, line := range strings.Split(strings.TrimPrefix(s, "\ufeff"), "\n") {
		name := strings.TrimSpace(line)
		if name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, "\x00\r") {
			out = append(out, name)
		}
	}
	return out, nil
}

type wslPortRule struct {
	spec     atomic.Pointer[wslPortSpec]
	listener net.Listener
	cancel   context.CancelFunc
}

func (r *wslPortRule) stop() {
	r.cancel()
	r.listener.Close()
}

func wslPortProbe(ctx context.Context, p wslPortSpec) error {
	names, err := wslPortDistros(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(names, p.distro) || p.host == 0 || p.guest == 0 || p.host == p.guest {
		return errors.New("请选择正在运行的发行版及两个不同的有效端口")
	}
	// Probe only the explicitly selected guest. Never install dependencies.
	probe, err := wslPortCommand(ctx, "--distribution", p.distro, "--exec", "/usr/bin/socat", "-u", "STDIN", fmt.Sprintf("TCP4:127.0.0.1:%d,connect-timeout=5", p.guest))
	if err != nil {
		return err
	}
	if err = probe.Run(); err != nil {
		return errors.New("无法通过发行版内的 /usr/bin/socat 连接目标端口")
	}
	return nil
}

// Prepare without touching the active rule. Only the UI commits the change.
func wslPortPrepare(ctx context.Context, old *wslPortRule, p wslPortSpec, probe func(context.Context, wslPortSpec) error, listen func(string, string) (net.Listener, error)) (net.Listener, error) {
	if err := probe(ctx, p); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if old != nil && old.spec.Load().host == p.host {
		return nil, nil // retain the socket; switch destination for future clients
	}
	return listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p.host))
}

func wslPortFinish(ctx context.Context, old *wslPortRule, p wslPortSpec, ln net.Listener, err error) (*wslPortRule, error) {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if ln != nil {
			ln.Close()
		}
		return old, err
	}
	return wslPortApply(old, p, ln), nil
}

func wslPortApply(old *wslPortRule, p wslPortSpec, ln net.Listener) *wslPortRule {
	if ln == nil {
		old.spec.Store(&p)
		return old
	}
	life, cancel := context.WithCancel(context.Background())
	r := &wslPortRule{listener: ln, cancel: cancel}
	r.spec.Store(&p)
	go r.serve(life)
	if old != nil {
		old.stop()
	}
	return r
}

func (r *wslPortRule) serve(ctx context.Context) {
	defer r.stop()
	slots := make(chan struct{}, 8)
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		target := r.spec.Load()
		go func() {
			defer func() { conn.Close(); <-slots }()
			// Release active pipes and blocked I/O as soon as this rule is revoked.
			stop := context.AfterFunc(ctx, func() { conn.Close() })
			defer stop()
			check, cancel := context.WithTimeout(ctx, 5*time.Second)
			names, err := wslPortDistros(check)
			cancel()
			if err != nil || !slices.Contains(names, target.distro) {
				return
			}
			cmd, err := wslPortCommand(ctx, "--distribution", target.distro, "--exec", "/usr/bin/socat", "-T", "300", "STDIO", fmt.Sprintf("TCP4:127.0.0.1:%d,connect-timeout=5", target.guest))
			if err != nil {
				return
			}
			cmd.Stdin = conn
			cmd.WaitDelay = time.Second
			// os/exec copies Stdin in its own goroutine; explicitly close the
			// client socket when the output pipe reaches EOF to unblock that copy.
			pipe, err := cmd.StdoutPipe()
			if err != nil {
				return
			}
			if err = cmd.Start(); err != nil {
				return
			}
			_, _ = io.Copy(conn, pipe)
			conn.Close()
			_ = cmd.Wait()
		}()
	}
}

// Address/port rows have the same shape in every netsh display language.
func wslSystemPortRows(data string) (rows []string) {
	for _, s := range strings.Split(data, "\n") {
		f := strings.Fields(s)
		if len(f) != 4 {
			continue
		}
		if _, err := wslPortNumber(f[1]); err != nil {
			continue
		}
		if _, err := wslPortNumber(f[3]); err != nil {
			continue
		}
		rows = append(rows, net.JoinHostPort(f[0], f[1])+" → "+net.JoinHostPort(f[2], f[3]))
	}
	return rows
}

func wslSystemPorts(ctx context.Context) ([]string, error) {
	dir, err := sysdir.System()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "netsh.exe"), "interface", "portproxy", "show", "all")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return wslSystemPortRows(string(data)), nil
}

func newWslPortsView(inv *app.Invalidator) func(ui.C) {
	var list ipJob[[]string]
	var system ipJob[[]string]
	type added struct {
		listener net.Listener
		spec     wslPortSpec
		err      error
	}
	var adding chan added
	var checking context.Context
	var cancelCheck context.CancelFunc
	var editing *wslPortRule
	var rules []*wslPortRule
	var pending *wslPortSpec
	var remove *wslPortRule
	var selected, host, guest, msg string

	// Persisted ledger. Load once; a corrupt file keeps the page usable but
	// refuses every write path until the user repairs or clears it.
	var ledger wslPortLedger
	var ledgerErr error
	ledgerLoaded := false
	var replay ipJob[wslPortReplayOutcome]
	var armRemove string
	var clearArmed bool

	loadLedger := func() {
		ledger, ledgerErr = wslPortRulesLoad(wslPortRulesPath())
		ledgerLoaded = true
	}
	persistLedger := func(note string) {
		if ledgerErr != nil {
			msg = "账本处于损坏状态，已拒绝覆盖写入；请先修复或删除账本文件。"
			return
		}
		if err := wslPortRulesSave(wslPortRulesPath(), ledger); err != nil {
			msg = "保存持久账本失败：" + err.Error()
			return
		}
		if note != "" {
			msg = note
		}
	}
	livePorts := func() []uint16 {
		var ports []uint16
		for _, r := range rules {
			if p := r.spec.Load(); p != nil {
				ports = append(ports, p.host)
			}
		}
		return ports
	}
	isLive := func(port uint16) bool { return slices.Contains(livePorts(), port) }
	startReplay := func(pendingRules []wslPortLedgerRule) {
		if len(pendingRules) == 0 || replay.done != nil {
			return
		}
		replay.start(inv.Invalidate, 60*time.Second, func(ctx context.Context) (wslPortReplayOutcome, error) {
			return wslPortReplayRules(ctx, pendingRules), nil
		})
	}

	return func(c ui.C) {
		if !ledgerLoaded {
			loadLedger()
			if ledgerErr == nil && ledger.AutoRestore {
				startReplay(wslPortReplayPlan(ledger, livePorts()))
			}
		}
		list.poll()
		system.poll()
		replay.poll()
		if replay.status == "已完成" {
			o := replay.value
			replay = ipJob[wslPortReplayOutcome]{}
			var okCount, failCount int
			var fails []string
			for _, it := range o.items {
				idx := slices.IndexFunc(ledger.Rules, func(r wslPortLedgerRule) bool { return r.ID == it.id })
				if idx < 0 {
					continue // entry removed while the replay was in flight
				}
				if it.ok && it.rule != nil {
					rules = append(rules, it.rule)
					ledger.Rules[idx].LastStatus = "已恢复监听"
					okCount++
				} else {
					ledger.Rules[idx].LastStatus = "恢复失败：" + it.err
					failCount++
					fails = append(fails, fmt.Sprintf("%d（%s）", it.ports.host, it.err))
				}
				ledger.Rules[idx].LastAt = time.Now().Format("2006-01-02 15:04:05")
			}
			if len(o.items) > 0 {
				if err := wslPortRulesSave(wslPortRulesPath(), ledger); err != nil {
					msg = "恢复结果未能写回账本：" + err.Error()
				} else if failCount == 0 {
					msg = fmt.Sprintf("持久规则已恢复 %d 条。", okCount)
				} else {
					msg = fmt.Sprintf("持久规则恢复：成功 %d 条，失败 %d 条（%s）。", okCount, failCount, strings.Join(fails, "、"))
				}
			}
		}
		select {
		case a := <-adding:
			adding = nil
			r, err := wslPortFinish(checking, editing, a.spec, a.listener, a.err)
			cancelCheck()
			if err != nil {
				msg = err.Error()
			} else {
				if editing == nil {
					rules = append(rules, r)
				} else {
					rules[slices.Index(rules, editing)] = r
					editing = nil
				}
				msg = "规则已启用。"
			}
		default:
		}
		managementSection(c, "本机 WSL 端口规则", func() {
			ui.Wrap(c, "仅在归墟运行期间监听 Windows 回环地址。流量交给所选发行版内的 /usr/bin/socat；不修改 netsh 或防火墙。")
			if pending != nil {
				p := *pending
				title := "确认创建"
				if remove != nil {
					title = "确认撤销"
				} else if editing != nil {
					title = "确认修改"
					ui.Wrap(c, "原规则："+editing.spec.Load().String())
					ui.Wrap(c, "更换监听端口将断开旧连接；保留监听端口时仅新连接使用新目标。")
				}
				ui.Wrap(c, title+"："+p.String())
				if remove == nil {
					ui.Wrap(c, "本机其他进程也能连接此监听。需要目标发行版已有 socat；不会自动安装。")
				} else {
					ui.Wrap(c, "将断开此规则的现有连接。")
				}
				if ui.Button(c.Key("cancel-plan"), "取消").Clicked() {
					pending, remove = nil, nil
					editing = nil
					return
				}
				if ui.Button(c.Key("apply-plan"), title).Clicked() {
					if remove != nil {
						remove.stop()
						rules = slices.DeleteFunc(rules, func(r *wslPortRule) bool { return r == remove })
						msg = "规则已撤销。"
					} else {
						ch := make(chan added, 1)
						adding = ch
						msg = "正在确认目标并打开监听…"
						checking, cancelCheck = context.WithTimeout(context.Background(), 10*time.Second)
						go func(ctx context.Context, old *wslPortRule) {
							ln, err := wslPortPrepare(ctx, old, p, wslPortProbe, net.Listen)
							ch <- added{ln, p, err}
							inv.Invalidate()
						}(checking, editing)
					}
					pending, remove = nil, nil
				}
				return
			}
			busy := adding != nil || list.done != nil
			if adding != nil && ui.Button(c.Key("cancel-check"), "取消应用").Clicked() {
				cancelCheck()
			}
			if ui.Button(c.Key("discover"), "读取运行中的发行版").Disabled(busy).Clicked() {
				selected = ""
				msg = ""
				list.start(inv.Invalidate, 8*time.Second, wslPortDistros)
			}
			if list.status != "" {
				ui.Wrap(c, fmt.Sprintf("%s · %d 个发行版", list.status, len(list.value)))
			}
			for _, name := range list.value {
				if ui.Button(c.Key("distro-"+name), name).Outline().Disabled(busy || selected == name).Clicked() {
					selected = name
				}
			}
			ui.Wrap(c, "目标发行版："+selected)
			ui.TextField(c.Key("listen"), &host, "Windows 监听端口", "如 18080")
			ui.TextField(c.Key("guest"), &guest, "发行版服务端口", "如 8080")
			label := "预览新规则"
			if editing != nil {
				label = "预览修改"
				ui.Wrap(c, "正在编辑："+editing.spec.Load().String())
				if ui.Button(c.Key("cancel-edit"), "退出编辑").Disabled(busy).Clicked() {
					editing = nil
				}
			}
			if ui.Button(c.Key("preview-add"), label).Disabled(busy || selected == "").Clicked() {
				h, e := wslPortNumber(host)
				g, f := wslPortNumber(guest)
				switch {
				case e != nil || f != nil:
					msg = "两个端口均须为 1 至 65535 的数字"
				case h == g:
					msg = "请使用不同端口，避免镜像网络中的转发环路。"
				default:
					pending = &wslPortSpec{selected, h, g}
				}
			}
			ui.Wrap(c, fmt.Sprintf("本次运行创建的规则：%d", len(rules)))
			for _, r := range rules {
				p := r.spec.Load()
				ui.Wrap(c, p.String())
				if ui.Button(c.Key(fmt.Sprint("edit-", p.host)), "编辑").Disabled(busy).Clicked() {
					editing, selected = r, p.distro
					host, guest = strconv.Itoa(int(p.host)), strconv.Itoa(int(p.guest))
					msg = ""
				}
				if ui.Button(c.Key(fmt.Sprint("persist-", p.host)), "写入持久账本").Disabled(busy || editing != nil).Clicked() {
					led, _, err := wslPortLedgerUpsert(ledger, *p)
					if err != nil {
						msg = err.Error()
					} else {
						ledger = led
						persistLedger("已写入持久账本：重启归墟后该规则可恢复（或在恢复方式开关下自动恢复）。")
					}
				} else if slices.ContainsFunc(ledger.Rules, func(e wslPortLedgerRule) bool { return e.Host == p.host }) {
					ui.Wrap(c, "该端口已在持久账本中。")
				}
				if ui.Button(c.Key(fmt.Sprint("remove-", p.host)), "预览撤销").Disabled(busy || editing != nil).Clicked() {
					remove, pending = r, p
				}
			}
			ui.Wrap(c, "持久规则（重启归墟后仍在）").FontSize(c.Theme().Metrics.ScaledText(17)).Bold()
			ui.Wrap(c, "归墟不落 netsh、不弹提权：持久的是本工具自己的回环监听账本。恢复动作只发生在归墟运行且打开本页时；系统 portproxy 规则仍只读展示。")
			if ledgerErr != nil {
				ui.Wrap(c, "账本不可用："+ledgerErr.Error())
				clearLabel := "删除损坏账本文件"
				if clearArmed {
					clearLabel = "确认删除账本文件"
				}
				if ui.Button(c.Key("ledger-clear"), clearLabel).Clicked() {
					if !clearArmed {
						clearArmed = true
					} else if err := os.Remove(wslPortRulesPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
						msg = "删除账本文件失败：" + err.Error()
					} else {
						clearArmed = false
						ledger = wslPortLedger{}
						ledgerErr = nil
						persistLedger("损坏账本已删除，可重新建立规则。")
					}
				}
			} else {
				wantAuto := ledger.AutoRestore
				ui.Checkbox(c.Key("auto-restore"), &wantAuto, "恢复方式：打开本页时自动恢复（默认关：只入账本，点「恢复」才生效）")
				if wantAuto != ledger.AutoRestore {
					ledger.AutoRestore = wantAuto
					persistLedger("")
					if wantAuto {
						startReplay(wslPortReplayPlan(ledger, livePorts()))
					} else {
						msg = "已关闭自动恢复；账本保留，「立即恢复」仍可手动触发。"
					}
				}
				if plan := wslPortReplayPlan(ledger, livePorts()); len(plan) > 0 {
					ui.Wrap(c, fmt.Sprintf("待恢复：%d 条（未运行、无 socat 或端口被占的会如实失败并记入账本状态）", len(plan)))
					if ui.Button(c.Key("ledger-replay"), "立即恢复").Disabled(replay.done != nil).Clicked() {
						startReplay(plan)
					}
				}
				ui.Wrap(c, fmt.Sprintf("持久规则：%d 条", len(ledger.Rules)))
				for _, e := range ledger.Rules {
					line := e.String()
					if !e.Enabled {
						line += "（已停用）"
					}
					if e.LastStatus != "" {
						line += " 最近：" + e.LastStatus + " · " + e.LastAt
					}
					ui.Wrap(c, line)
					if isLive(e.Host) {
						ui.Wrap(c, "当前会话已监听此端口。")
					}
					label := "停用"
					if !e.Enabled {
						label = "启用"
					}
					if ui.Button(c.Key(fmt.Sprint("ledger-toggle-", e.ID)), label).Disabled(replay.done != nil).Clicked() {
						led, err := wslPortLedgerSetEnabled(ledger, e.ID, !e.Enabled)
						if err != nil {
							msg = err.Error()
						} else {
							ledger = led
							persistLedger("账本已更新。")
						}
					}
					rmLabel := "移除"
					if armRemove == e.ID {
						rmLabel = "确认移除"
					}
					if ui.Button(c.Key(fmt.Sprint("ledger-remove-", e.ID)), rmLabel).Disabled(replay.done != nil).Clicked() {
						if armRemove != e.ID {
							armRemove = e.ID
						} else if led, removed, err := wslPortLedgerRemove(ledger, e.ID); err != nil {
							msg = err.Error()
						} else {
							ledger, armRemove = led, ""
							persistLedger(fmt.Sprintf("已从账本移除 %d；当前会话监听未动，需要断开请点该规则的「预览撤销」。", removed.Host))
						}
					} else if armRemove != "" && armRemove != e.ID {
						armRemove = ""
					}
				}
			}
			if ui.Button(c.Key("system-rules"), "读取系统 portproxy 规则（只读）").Disabled(system.done != nil).Clicked() {
				system.start(inv.Invalidate, 8*time.Second, wslSystemPorts)
			}
			if system.status != "" {
				ui.Wrap(c, fmt.Sprintf("%s · 系统规则 %d 条", system.status, len(system.value)))
				ui.Wrap(c, "以上为系统 netsh 现态，均非归墟账本创建；归墟只读展示，不创建、不清理、不改防火墙。")
			}
			for _, line := range system.value {
				ui.Wrap(c, line)
			}
			if msg != "" {
				ui.Wrap(c, msg)
			}
		})
	}
}
