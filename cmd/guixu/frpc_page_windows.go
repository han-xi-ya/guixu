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
	"guixu/internal/spec"
	gxui "guixu/internal/ui"
)

// The owner cancels life on shutdown (not on navigation).
func frpcPage(life context.Context, inv *vivaapp.Invalidator, root string) func(ui.C) {
	store := frpcStore{filepath.Join(root, "frpc-managed")}
	var versions []string
	var tag, selected, path, msg string
	var tab string // 右上角标签：空为控制台，否则为版本管理。
	var op ipJob[string]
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
	return func(c ui.C) {
		pending := op.done != nil
		op.poll()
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
						ui.Text(c, "官方版本标签").Bold().Grow(1)
						if len(versions) > 0 {
							gxui.Badge(c, "本地 "+strconv.Itoa(len(versions))+" 个版本", gxui.BadgeNeutral)
						}
					})
					ui.TextField(c.Key("tag"), &tag, "官方版本标签", "v0.71.0")
					if gxui.Button(c.Key("install"), "下载并校验官方版本", gxui.ButtonToolbar).Outline().Disabled(busy).Clicked() {
						v := strings.TrimSpace(tag)
						op.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) { return "", store.install(ctx, v, nanaGet) })
					}
					for _, v := range versions {
						if gxui.Button(c.Key(v), "选择 "+v, gxui.ButtonInline).Outline().Disabled(busy || selected == v).Clicked() {
							selected = v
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
