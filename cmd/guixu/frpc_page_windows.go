package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
	gxui "guixu/internal/ui"
)

// The owner cancels life on shutdown (not on navigation).
func frpcPage(life context.Context, inv *vivaapp.Invalidator, root string) func(ui.C) {
	store := frpcStore{filepath.Join(root, "frpc-managed")}
	art := artifact.New()
	art.CacheFile = dataroot.ReleasesCacheFileIn(root) // 清单落盘缓存：重启不冷拉，限流止血
	fetch := func(ctx context.Context, a artifact.Asset, want, dst string, report func(int64, int64)) error {
		_, err := art.FetchContext(ctx, a, want, dst, report)
		return err
	}
	var versions []string
	var tag, selected, path, msg string
	var tab string // 右上角标签：空为控制台，否则为版本管理。
	var op ipJob[string]
	var list ipJob[[]frpcRelease]
	var progress *gxui.DownloadProgress
	var installing bool
	var installNote string
	var run *exec.Cmd
	var exited chan error
	var launching ipJob[*exec.Cmd]
	var runningPath string
	first := true
	refresh := func() {
		var err error
		versions, err = store.versions()
		if err != nil {
			msg = "读取本地版本失败"
		}
	}
	loadList := func() {
		list.start(inv.Invalidate, time.Minute, func(context.Context) ([]frpcRelease, error) {
			rs, stale, err := art.Releases("fatedier", "frp")
			if err != nil {
				return nil, err
			}
			if stale {
				return nil, errors.New("官方发布源不可达，请稍后重试")
			}
			return frpcUpstream(rs), nil
		})
	}
	startInstall := func(rel frpcRelease) {
		current := new(gxui.DownloadProgress)
		progress, installing, installNote = current, true, ""
		op.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) {
			return "", store.installAsset(ctx, rel.tag, rel.asset, rel.digest, fetch, func(n, t int64) {
				if current.Report(n, t) {
					inv.Invalidate()
				}
			})
		})
	}
	return func(c ui.C) {
		pending := op.done != nil
		op.poll()
		list.poll()
		if pending && op.done == nil {
			progress = nil
			if installing {
				installing, installNote = false, op.status
			}
		}
		wasLaunching := launching.done != nil
		launching.poll()
		if wasLaunching && launching.done == nil {
			run = launching.value
			if run == nil {
				msg = launching.status
			} else {
				msg = ""
				ch := make(chan error, 1)
				exited = ch
				go func(cmd *exec.Cmd) { ch <- cmd.Wait(); inv.Invalidate() }(run)
			}
		}
		if first || pending && op.done == nil {
			first = false
			refresh()
		}
		select {
		case err := <-exited:
			run = nil
			exited = nil
			msg = "客户端已退出"
			if err != nil {
				msg = "客户端已停止或异常退出"
			}
		default:
		}
		busy := op.done != nil || launching.done != nil || run != nil
		managementPage(c, spec.AppFrpc, "手动管理", spec.AppFrpc, "仅管理 fatedier/frp 官方 Windows amd64 客户端；安装、选择版本及校验均不会启动隧道。", &managementTabs{Tab: &tab}, func(active string) {
			if active == gxui.VersionsTab {
				managementSection(c, "版本托管", func() {
					ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "官方远程版本").Bold().Grow(1)
						if len(versions) > 0 {
							gxui.Badge(c, "本地 "+strconv.Itoa(len(versions))+" 个版本", gxui.BadgeNeutral)
						}
						if list.status != "" && gxui.Button(c.Key("reload"), "重新获取列表", gxui.ButtonInline).Ghost().Disabled(busy || list.done != nil).Clicked() {
							loadList()
						}
					})
					if list.status == "" && !busy {
						loadList() // 进标签首帧自动拉上游（幂等：在途/已完都不重发）
					}
					switch {
					case list.done != nil:
						ui.Wrap(c, "正在获取官方版本列表…").Muted()
					case list.status == "已完成":
						if len(list.value) == 0 {
							ui.Wrap(c, "上游近 60 条发布里没有可托管的 Windows amd64 稳定版（需官方 SHA-256 归档）。").Muted()
						}
					case list.status != "":
						ui.Wrap(c, "远程版本列表没拿到："+list.status).Color(c.Theme().Danger)
					}
					frpcRemoteRows(c, list.value, versions, busy || list.done != nil, startInstall)
					if op.done != nil && progress != nil {
						progress.View(c)
						if gxui.Button(c.Key("cancel-dl"), "取消下载", gxui.ButtonInline).Outline().Clicked() {
							op.cancel()
						}
					}
					if installNote != "" {
						ui.Wrap(c, "官方版本下载："+installNote).Muted()
					}
					ui.Divider(c).FillWidth()
					ui.TextField(c.Key("tag"), &tag, "手输官方版本标签（列表之外的历史版本）", "v0.71.0")
					if gxui.Button(c.Key("install"), "下载并校验官方版本", gxui.ButtonToolbar).Outline().Disabled(busy).Clicked() {
						v := strings.TrimSpace(tag)
						current := new(gxui.DownloadProgress)
						progress, installing, installNote = current, true, ""
						op.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) {
							return "", store.installTag(ctx, v, nanaGet, fetch, func(n, t int64) {
								if current.Report(n, t) {
									inv.Invalidate()
								}
							})
						})
					}
					if len(versions) > 0 {
						ui.Divider(c).FillWidth()
						ui.Text(c, "选择本地版本").Bold()
						for _, v := range versions {
							if gxui.Button(c.Key(v), "选择 "+v, gxui.ButtonInline).Outline().Disabled(busy || selected == v).Clicked() {
								selected = v
							}
						}
					}
				})
			} else {
				managementSection(c, "运行控制", func() {
					ui.Flow(c).Gap(8).Items(ui.Center).Children(func() {
						if selected == "" {
							ui.Text(c, "尚未选择客户端版本").Muted()
						} else {
							ui.Text(c, "所选版本："+selected).Bold()
						}
						if run == nil {
							gxui.Badge(c, "未运行", gxui.BadgeNeutral)
						} else {
							gxui.Badge(c, "运行中", gxui.BadgeAccent)
						}
					})
					if run == nil {
						ui.Wrap(c, "本机 TOML 配置文件路径").Bold()
						ui.TextField(c.Key("path"), &path, "本机 TOML 配置文件（仅输入路径）", `C:\frp\frpc.toml`)
					} else {
						ui.Wrap(c, fmt.Sprintf("PID %d · %s", run.Process.Pid, runningPath)).Muted()
					}
					ui.Wrap(c, "启动会按配置连接服务器。仅使用可信配置；归墟不读取或显示配置正文、客户端输出，不修改防火墙。")
					exe := filepath.Join(store.root, selected, "frpc.exe")
					for _, action := range []string{"校验配置", "启动并连接"} {
						control := gxui.Button(c.Key(action), action, gxui.ButtonToolbar)
						if action == "校验配置" {
							control = control.Outline()
						}
						if control.Disabled(busy || selected == "" || path == "").Clicked() {
							file, err := frpcConfig(path)
							if err != nil {
								msg = err.Error()
								continue
							}
							if action == "校验配置" {
								op.start(inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) { return "", frpcVerify(ctx, exe, file) })
								msg = ""
							} else {
								runningPath, msg = file, "正在校验并启动…"
								launching.start(inv.Invalidate, time.Minute, func(ctx context.Context) (*exec.Cmd, error) {
									return frpcStart(life, ctx, exe, file)
								})
							}
						}
					}
					if gxui.Button(c.Key("stop"), "停止本次启动的客户端", gxui.ButtonToolbar).DestructiveOutline().Disabled(run == nil).Clicked() {
						if err := run.Process.Kill(); err != nil {
							msg = "停止失败，请检查进程状态"
						}
					}
					if op.status != "" {
						ui.Wrap(c, op.status)
					}
					if msg != "" {
						ui.Wrap(c, msg)
					}
				})
			}
		})
	}
}

// frpcRemoteRows 画远程官方版本行：已装的给「已在本地」徽标，未装的给「下载并校验」；
// rows 已由上游闸筛好排好（frpcUpstream），这里只管上屏。busy 含在途列表/在途下载。
func frpcRemoteRows(c ui.C, rows []frpcRelease, versions []string, busy bool, download func(frpcRelease)) {
	for i, rel := range rows {
		if i >= frpcRemoteShown {
			ui.Wrap(c, fmt.Sprintf("仅列最近 %d 条稳定版；更早版本可在下方手输标签安装。", frpcRemoteShown)).Muted().FontSize(12)
			break
		}
		row := c.Key("remote-" + rel.tag)
		installed := false
		for _, v := range versions {
			if v == rel.tag {
				installed = true
				break
			}
		}
		ui.Row(row).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(row, rel.tag).Bold()
			if rel.date != "" {
				ui.Text(row, rel.date).Muted().FontSize(12)
			}
			ui.Text(row, ledger.SizeText(rel.size)).Muted().FontSize(12)
			ui.Spacer(row).Grow(1)
			if installed {
				gxui.Badge(row, "已在本地", gxui.BadgeNeutral)
			} else if gxui.Button(row.Key("dl"), "下载并校验", gxui.ButtonInline).Outline().Disabled(busy).Clicked() {
				download(rel)
			}
		})
	}
}

func frpcConfig(raw string) (string, error) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if !filepath.IsAbs(p) || len(filepath.VolumeName(p)) != 2 || !strings.EqualFold(filepath.Ext(p), ".toml") {
		return "", errors.New("请选择本机盘符上的绝对 TOML 路径")
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("配置文件不存在或不是普通文件")
	}
	return p, nil
}
func frpcVerify(ctx context.Context, exe, file string) error {
	cmd := exec.CommandContext(ctx, exe, "verify", "-c", file)
	cmd.Dir = filepath.Dir(file)
	if cmd.Run() != nil {
		return errors.New("配置校验失败，请检查所选版本与 TOML 配置")
	}
	return nil
}

func frpcStart(life, verifyCtx context.Context, exe, file string) (*exec.Cmd, error) {
	if err := frpcVerify(verifyCtx, exe, file); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(life, exe, "-c", file)
	cmd.Dir = filepath.Dir(file)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x10} // CREATE_NEW_CONSOLE
	if err := cmd.Start(); err != nil {
		return nil, errors.New("未能启动客户端")
	}
	return cmd, nil
}
