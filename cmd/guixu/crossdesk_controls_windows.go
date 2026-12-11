package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"golang.org/x/sys/windows/registry"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

const crossdeskRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const crossdeskRunValue = "guixu-crossdesk"

func crossdeskCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return `"` + exe + `" start crossdesk`, nil
}

func crossdeskRunRead(path string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	cmd, _, err := k.GetStringValue(crossdeskRunValue)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return cmd, err == nil, err
}

func crossdeskRunSet(path string, enable bool) error {
	if enable {
		cmd, err := crossdeskCommand()
		if err != nil {
			return err
		}
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetStringValue(crossdeskRunValue, cmd)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		err = k.DeleteValue(crossdeskRunValue)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// Each attempt binds the observed exit to our own child, never a process found by name.
// Cancellation stops supervision, not CrossDesk itself.
func crossdeskChild(ctx context.Context, pinned string) (string, <-chan error, error) {
	root := dataroot.Root()
	var cmd *exec.Cmd
	var version string
	err := ledger.WithOwnWrite(root, func(book *ledger.OwnLedger) error {
		e := book.Entries["crossdesk"]
		if e == nil || e.ActiveVersion == "" {
			return errors.New("未选择 CrossDesk 托管版本")
		}
		version = e.ActiveVersion
		if pinned != "" && version != pinned {
			return errors.New("生效版本已变化，请重新启用守护")
		}
		dir, err := engine.LocalVersionDir(root, book, "crossdesk", version)
		if err != nil {
			return err
		}
		s, _ := spec.Get("crossdesk")
		ps, err := procinfo.FindByName(s.Process.Exe)
		if err != nil {
			return err
		}
		if len(ps) != 0 {
			return errors.New("已有 CrossDesk 实例；未接管或启动第二份")
		}
		cmd = exec.Command(filepath.Join(dir, s.Process.Exe), s.Process.Args...)
		cmd.Dir = dir
		if err := ctx.Err(); err != nil {
			return err
		}
		return cmd.Start()
	})
	if err != nil {
		return "", nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return version, exited, nil
}

func crossdeskWatch(ctx context.Context, launch func(context.Context, string) (string, <-chan error, error),
	base time.Duration, status func(string)) string {
	var pinned string
	for attempt := 0; ctx.Err() == nil; attempt++ {
		version, exited, err := launch(ctx, pinned)
		if err != nil {
			return "守护关闭：" + err.Error()
		}
		pinned = version
		status("正在守护本次启动的 " + version)
		select {
		case <-ctx.Done():
			return "守护已关闭"
		case err = <-exited:
		}
		if err == nil {
			return "CrossDesk 正常退出；守护已关闭"
		}
		if attempt == 4 {
			return "CrossDesk 多次异常退出；守护已关闭：" + err.Error()
		}
		delay := base << attempt
		status(fmt.Sprintf("异常退出，%s 后重试：%v", delay, err))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "守护已关闭"
		case <-timer.C:
		}
	}
	return "守护已关闭"
}

func crossdeskControls(life context.Context, inv *app.Invalidator) func(ui.C) {
	var stop context.CancelFunc
	var stopping bool
	note := "守护关闭"
	var loaded, exists bool
	var cmd, runNote string
	var readErr error
	refresh := func() {
		cmd, exists, readErr = crossdeskRunRead(crossdeskRunKey)
	}
	return func(c ui.C) {
		if !loaded {
			refresh()
			loaded = true
		}
		managementSection(c, "CrossDesk 登录启动与进程守护", func() {
			ui.Wrap(c, "自启仅限当前 Windows 用户：登录时由归墟启动生效的托管便携版，不注册系统服务。")
			label := "开启登录自启"
			if readErr != nil {
				ui.Wrap(c, "无法读取登录项："+readErr.Error())
			} else if exists {
				label = "移除登录自启"
				want, err := crossdeskCommand()
				if err != nil || !strings.EqualFold(cmd, want) {
					ui.Wrap(c, "登录项与当前归墟命令不符："+cmd)
				} else {
					ui.Wrap(c, "已设置登录启动："+cmd)
				}
			}
			if ui.Button(c.Key("crossdesk-login"), label).Disabled(readErr != nil).Clicked() {
				err := crossdeskRunSet(crossdeskRunKey, !exists)
				runNote = ""
				if err != nil {
					runNote = err.Error()
				}
				refresh()
			}
			if ui.Button(c.Key("crossdesk-refresh"), "重读登录项").Outline().Clicked() {
				refresh()
				runNote = ""
			}
			if runNote != "" {
				ui.Wrap(c, runNote)
			}
			ui.Wrap(c, "守护默认关闭，仅在本次归墟运行期间有效。只启动并观察自己的子进程；正常退出不重启，异常退出最多退避重试四次。关闭守护不会结束 CrossDesk。")
			ui.Wrap(c, note)
			if stop == nil {
				if ui.Button(c.Key("crossdesk-watch"), "启动并守护托管版本").Disabled(life.Err() != nil).Clicked() {
					ctx, cancel := context.WithCancel(life)
					stop = cancel
					note = "正在核对托管版本和现有实例"
					go func() {
						result := crossdeskWatch(ctx, crossdeskChild, 2*time.Second, func(s string) {
							inv.Post(func() {
								if !stopping {
									note = s
								}
							})
						})
						cancel()
						inv.Post(func() { stop = nil; stopping = false; note = result })
					}()
				}
			} else if ui.Button(c.Key("crossdesk-unwatch"), "关闭守护").Disabled(stopping).Clicked() {
				stopping = true
				note = "正在关闭守护"
				stop()
			}
		})
	}
}
