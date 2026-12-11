package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/service"
	"guixu/internal/platform/windows/sysdir"
)

var usbBus = regexp.MustCompile(`^[0-9]{1,4}-[0-9]{1,4}(\.[0-9]{1,3})?$`)
var usbGUID = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var errUSBNotInstalled = errors.New("在标准安装目录未找到 usbipd-win")

type wslUSBDevice struct {
	BusID, Description, InstanceID, PersistedGuid, StubInstanceId, ClientIPAddress, State string
	IsForced                                                                              bool
}

func (d wslUSBDevice) stateName() string {
	switch strings.ToLower(strings.TrimSpace(d.State)) {
	case "incompatible hub", "incompatible":
		return "不兼容"
	case "attached":
		return "已附加"
	case "shared", "shared (forced)":
		return "已绑定"
	case "not shared":
		return "未绑定"
	case "":
	default:
		return "未知：" + d.State
	}
	switch {
	case d.ClientIPAddress != "" || d.StubInstanceId != "":
		return "已附加"
	case d.PersistedGuid != "":
		return "已绑定"
	default:
		return "未绑定"
	}
}

func (d wslUSBDevice) args(op string) []string {
	if op == "解绑" && d.BusID == "" && usbGUID.MatchString(d.PersistedGuid) && d.stateName() == "已绑定" {
		return []string{"unbind", "--guid", d.PersistedGuid}
	}
	if d.InstanceID == "" || !usbBus.MatchString(d.BusID) {
		return nil
	}
	switch d.stateName() {
	case "未绑定":
		if op == "绑定" {
			return []string{"bind", "--busid", d.BusID}
		}
	case "已绑定":
		if op == "附加" {
			return []string{"attach", "--wsl", "--busid", d.BusID}
		}
		if op == "解绑" {
			return []string{"unbind", "--busid", d.BusID}
		}
	case "已附加":
		if op == "分离" {
			return []string{"detach", "--busid", d.BusID}
		}
	}
	return nil
}

func usbLocalCommand(args ...string) ([]byte, error) {
	dir, err := sysdir.ProgramFiles()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "usbipd-win", "usbipd.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, errUSBNotInstalled
		}
		return nil, fmt.Errorf("%w %s %s", err, strings.TrimSpace(stderr.String()), strings.TrimSpace(string(out)))
	}
	return out, nil
}

func usbCurrentDevices() ([]wslUSBDevice, error) {
	return usbReadDevices(usbLocalCommand)
}

func usbReadDevices(command func(...string) ([]byte, error)) ([]wslUSBDevice, error) {
	out, err := command("state")
	if err != nil {
		return nil, err
	}
	out = bytes.TrimSpace(bytes.TrimPrefix(out, []byte{0xef, 0xbb, 0xbf}))
	var doc struct{ Devices []wslUSBDevice }
	if len(out) > 0 && out[0] == '[' {
		err = json.Unmarshal(out, &doc.Devices)
	} else {
		err = json.Unmarshal(out, &doc)
	}
	if err != nil {
		return nil, fmt.Errorf("读取 usbipd state：%w", err)
	}
	if doc.Devices == nil {
		return nil, errors.New("usbipd state 未返回设备表")
	}
	return doc.Devices, nil
}

func usbDeviceStatus(rows []wslUSBDevice, err error) string {
	switch {
	case errors.Is(err, errUSBNotInstalled):
		return "未检测到 usbipd-win（标准安装目录）。可从官方发布页手动安装，然后刷新设备，无需重启归墟。"
	case err != nil:
		return "usbipd-win 不可用：" + err.Error() + "。请检查安装、服务状态及权限后刷新设备，无需重启归墟。"
	case len(rows) == 0:
		return "未发现 USB 设备。连接设备后刷新即可，无需重启归墟。"
	default:
		return fmt.Sprintf("本机设备记录：%d", len(rows))
	}
}

// A normal usbipd bind publishes the device to every client able to reach
// the service. Never create a binding on a wildcard or LAN listener.
// Query the service identity as well as the address: an unrelated process
// listening on loopback is not evidence that usbipd is restricted to it.
func usbCheckBindScope() error {
	endpoints, err := releaseEndpoints(3240)
	if err != nil {
		return err
	}
	hostPid, err := service.ProcessID("usbipd")
	if err != nil {
		return err
	}
	found := false
	for _, ep := range endpoints {
		if ep.protocol != "TCP" || ep.state != 2 {
			continue
		}
		if hostPid == 0 || ep.pid != hostPid {
			return errors.New("无法确认此监听属于 usbipd 服务，已拒绝绑定。")
		}
		if !ep.local.Addr().Unmap().IsLoopback() {
			return errors.New("usbipd 端口并非仅监听本机回环地址；为避免远程共享，已拒绝绑定。")
		}
		found = true
	}
	if !found {
		return errors.New("未发现本机回环 USB/IP 监听，不启动服务、不创建绑定。")
	}
	return nil
}

func usbApply(d wslUSBDevice, op string) error {
	args := d.args(op)
	if args == nil {
		return errors.New("设备当前不允许此操作")
	}
	rows, err := usbCurrentDevices()
	if err != nil {
		return err
	}
	if !slices.Contains(rows, d) {
		return errors.New("设备身份或状态已变化，请重新选择")
	}
	if op == "绑定" {
		if err := usbCheckBindScope(); err != nil {
			return err
		}
	}
	_, err = usbLocalCommand(args...)
	return err
}

func newWslUSBView(inv *app.Invalidator) func(ui.C) {
	type result struct {
		rows     []wslUSBDevice
		status   string
		attached *wslUSBDevice
	}
	done := make(chan result, 1)
	var rows []wslUSBDevice
	var target, remembered wslUSBDevice
	var pending, status string
	var started, busy bool

	// 自动共享账本（持久）。重放在飞期间账本编辑一律禁用，
	// 结果整体替换快照，杜绝并发改账本互相覆盖。
	var share wslUSBShareLedger
	var shareErr error
	shareLoaded := false
	replayResults := make(chan wslUSBShareOutcome, 1)
	var replaying bool
	var replayNote string
	var autoRan, clearArmed bool
	var armRemove string

	startReplay := func() {
		if replaying || shareErr != nil {
			return
		}
		replaying = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			o := wslUSBShareReplay(ctx, share, usbCurrentDevices, func(d wslUSBDevice) error { return usbApply(d, "附加") })
			if len(o.Updated.Entries) > 0 {
				if err := wslUSBShareSave(wslUSBSharePath(), o.Updated); err != nil {
					o.Summary += "；账本状态写回失败：" + err.Error()
				}
			}
			replayResults <- o
			inv.Invalidate()
		}()
	}
	persistShare := func(note string) {
		if err := wslUSBShareSave(wslUSBSharePath(), share); err != nil {
			status = "保存自动共享账本失败：" + err.Error()
			return
		}
		if note != "" {
			status = note
		}
	}

	run := func(device wslUSBDevice, op string) {
		pending, busy, status = "", true, "正在读取本机设备…"
		go func() {
			var r result
			if op != "" {
				if err := usbApply(device, op); err != nil {
					r.status = op + "未完成：" + err.Error() + "。 "
				} else {
					r.status = op + "命令已完成。 "
					if op == "附加" {
						r.attached = &device
					}
				}
			}
			var err error
			r.rows, err = usbCurrentDevices()
			r.status += usbDeviceStatus(r.rows, err)
			done <- r
			inv.Invalidate()
		}()
	}
	return func(c ui.C) {
		if !shareLoaded {
			share, shareErr = wslUSBShareLoad(wslUSBSharePath())
			shareLoaded = true
		}
		if !started {
			started = true
			run(wslUSBDevice{}, "")
		}
		select {
		case r := <-done:
			rows, status, busy = r.rows, r.status, false
			if r.attached != nil {
				remembered = *r.attached
			}
		default:
		}
		select {
		case o := <-replayResults:
			replaying = false
			share = o.Updated
			replayNote = o.Summary
			if !autoRan {
				autoRan = true
			}
		default:
		}
		// 总开关开启时，本页每个进程会话自动补打一发（账本可用且有启用的条目）。
		if !replaying && !autoRan && share.AutoAttach && shareErr == nil && slices.ContainsFunc(share.Entries, func(e wslUSBShareEntry) bool { return e.Enabled }) {
			autoRan = true
			startReplay()
		}
		ui.Scroll(c.Key("wsl-usb")).Fill().Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "本机 USB 直通")
				ui.Wrap(c, "附加到本机默认 WSL 2 环境；同一虚拟机内的发行版均可访问。不会自动安装驱动、绑定设备、启动共享服务或修改防火墙。")
				ui.Wrap(c, status)
				if pending != "" {
					ui.Wrap(c, fmt.Sprintf("确认%s设备 %s？ 总线 %s · %s", pending, target.Description, target.BusID, target.InstanceID))
					switch pending {
					case "绑定":
						ui.Wrap(c, "绑定会持久保留，需要管理员权限。仅允许当前 USB/IP 端口仅监听回环地址；以后更改服务监听范围可能暴露此设备。")
					case "解绑":
						ui.Wrap(c, "将移除该设备的持久绑定，需要管理员权限。")
					case "附加":
						ui.Wrap(c, "Windows 将暂时无法使用此设备，请先保存数据。")
					case "分离":
						ui.Wrap(c, "将断开当前客户端，请先停止读写并卸载文件系统。")
					}
					if ui.Button(c.Key("usb-confirm"), "确认"+pending).Clicked() {
						run(target, pending)
					}
					if ui.Button(c.Key("usb-cancel"), "取消").Clicked() {
						pending = ""
					}
					return
				}
				if ui.Button(c.Key("usb-refresh"), "刷新设备").Disabled(busy).Clicked() {
					run(wslUSBDevice{}, "")
				}
				if ui.Button(c.Key("usb-official"), "usbipd-win 官方发布页").Clicked() {
					if err := procexec.OpenShell("https://github.com/dorssel/usbipd-win/releases"); err != nil {
						status = "无法打开官方发布页：" + err.Error()
					}
				}
				ui.Wrap(c, "自动共享账本").FontSize(c.Theme().Metrics.ScaledText(17)).Bold()
				ui.Wrap(c, "登记「设备 → 自动附加」的期望。归墟不建计划任务、不弹提权：重放只发生在归墟运行且打开本页时（首次进入补打一发、手动「立即重放」再补打）；绑定永远手动，未绑定设备在重放中如实跳过。")
				if replaying {
					ui.Wrap(c, "自动共享重放执行中…（账本编辑已暂停）")
				}
				if replayNote != "" {
					ui.Wrap(c, "最近重放："+replayNote)
				}
				if shareErr != nil {
					ui.Wrap(c, "账本不可用："+shareErr.Error())
					clearLabel := "删除损坏账本文件"
					if clearArmed {
						clearLabel = "确认删除账本文件"
					}
					if ui.Button(c.Key("usb-ledger-clear"), clearLabel).Disabled(replaying).Clicked() {
						if !clearArmed {
							clearArmed = true
						} else if err := os.Remove(wslUSBSharePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
							status = "删除账本文件失败：" + err.Error()
						} else {
							clearArmed = false
							share, shareErr = wslUSBShareLedger{}, nil
							status = "损坏账本已删除，可重新登记。"
						}
					}
				} else {
					wantAuto := share.AutoAttach
					ui.Checkbox(c.Key("usb-auto"), &wantAuto, "开机自动共享总开关（默认关；开启即按账本补打一发）")
					if wantAuto != share.AutoAttach {
						share.AutoAttach = wantAuto
						if err := wslUSBShareSave(wslUSBSharePath(), share); err != nil {
							status = "保存自动共享账本失败：" + err.Error()
						} else if wantAuto {
							status = "已开启开机自动共享，并立即按账本补打一发（结果见账本行内状态）。"
							startReplay()
						} else {
							status = "已关闭开机自动共享；在飞重放的本页结果仍会落账，显式「立即重放」不受总开关限制。"
						}
					}
					if ui.Button(c.Key("usb-replay-now"), "立即重放").Disabled(replaying || busy).Clicked() {
						startReplay()
					}
					ui.Wrap(c, fmt.Sprintf("账本条目：%d", len(share.Entries)))
					for i, e := range share.Entries {
						line := e.Description + "（" + e.BusID + "）"
						if !e.Enabled {
							line += "（已停用）"
						}
						if e.LastStatus != "" {
							line += " 最近：" + e.LastStatus + " · " + e.LastAt
						}
						ui.Wrap(c, line)
						toggle := "停用"
						if !e.Enabled {
							toggle = "启用"
						}
						if ui.Button(c.Key(fmt.Sprintf("usb-share-toggle-%d", i)), toggle).Disabled(replaying).Clicked() {
							led, err := wslUSBShareSetEnabled(share, e.ID, !e.Enabled)
							if err != nil {
								status = err.Error()
							} else {
								share = led
								persistShare("账本已更新。")
							}
						}
						rmLabel := "移除"
						if armRemove == e.ID {
							rmLabel = "确认移除"
						}
						if ui.Button(c.Key(fmt.Sprintf("usb-share-remove-%d", i)), rmLabel).Disabled(replaying).Clicked() {
							if armRemove != e.ID {
								armRemove = e.ID
							} else if led, removed, err := wslUSBShareRemove(share, e.ID); err != nil {
								status = err.Error()
							} else {
								share, armRemove = led, ""
								persistShare(fmt.Sprintf("已移除 %s（%s）的自动共享登记；usbipd 的系统绑定未动，需要退绑请点该设备的「解绑」。", removed.BusID, removed.Description))
							}
						} else if armRemove != "" && armRemove != e.ID {
							armRemove = ""
						}
					}
				}
				if remembered.InstanceID != "" {
					ui.Wrap(c, "本次会话上次附加："+remembered.Description+"（仅手动重放，不自动绑定）")
					for _, d := range rows {
						if d.InstanceID == remembered.InstanceID && d.BusID == remembered.BusID && d.PersistedGuid == remembered.PersistedGuid && d.args("附加") != nil {
							if ui.Button(c.Key("usb-replay"), "重新附加此设备").Disabled(busy).Clicked() {
								target, pending = d, "附加"
							}
							break
						}
					}
				}
				for i, d := range rows {
					ui.Column(c.Key(fmt.Sprintf("usb-row-%d", i))).FillWidth().Gap(4).Pad(8).Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
						where := d.BusID
						if where == "" {
							where = "未连接 · " + d.PersistedGuid
						}
						label := d.stateName()
						if d.IsForced {
							label += " · 强制绑定"
						}
						if d.ClientIPAddress != "" {
							label += " · 客户端 " + d.ClientIPAddress
						}
						ui.Wrap(c, where+"  "+d.Description+"  "+label)
						ui.Wrap(c, d.InstanceID).Muted()
						ui.Row(c).Gap(6).Children(func() {
							for _, op := range []string{"绑定", "附加", "分离", "解绑"} {
								if d.args(op) != nil && ui.Button(c.Key(fmt.Sprintf("usb-%d-%s", i, op)), op).Disabled(busy || replaying).Clicked() {
									target, pending = d, op
								}
							}
							if usbConnectedDevice(d) && ui.Button(c.Key(fmt.Sprintf("usb-share-%d", i)), "登记自动共享").Disabled(busy || replaying || shareErr != nil).Clicked() {
								led, entry, existed, err := wslUSBShareRegister(share, d)
								if err != nil {
									status = err.Error()
								} else if err := wslUSBShareSave(wslUSBSharePath(), led); err != nil {
									status = "保存自动共享账本失败：" + err.Error()
								} else {
									share = led
									if existed {
										status = fmt.Sprintf("设备 %s（%s）的自动共享登记已刷新。", entry.BusID, entry.Description)
									} else {
										status = fmt.Sprintf("已登记：%s（%s）自动附加到本机 WSL（重放见上方账本，仅归墟在跑时生效）。", entry.BusID, entry.Description)
									}
								}
							}
						})
					})
				}
			})
		})
	}
}
