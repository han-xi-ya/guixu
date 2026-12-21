package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/pathinfo"
	gx "guixu/internal/ui"
)

type instanceRunner func(context.Context, string, ...string) (string, error)

func (p instancePlan) staged() bool { return p.op == "克隆" || p.op == "压缩" }

type stageSnapshot struct {
	title, phase, detail string
	active, cancellable  bool
}
type wslStageMonitor struct {
	mu     sync.Mutex
	state  stageSnapshot
	cancel context.CancelFunc
}

func (m *wslStageMonitor) snapshot() stageSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}
func (m *wslStageMonitor) requestCancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.cancellable {
		m.cancel()
		m.state.cancellable = false
		m.state.phase += "（正在取消）"
	}
}
func (m *wslStageMonitor) banner(c ui.C) {
	s := m.snapshot()
	if s.title == "" {
		return
	}
	managementSection(c, s.title, func() {
		tone := wslToneNeutral
		switch {
		case strings.HasPrefix(s.phase, "失败"):
			tone = wslToneDanger
		case s.active:
			tone = wslToneWarning
		case strings.HasPrefix(s.phase, "已取消"):
			tone = wslToneNeutral
		case s.detail != "":
			tone = wslToneAccent
		}
		wslCallout(c, tone, func(c ui.C) {
			ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				label := "已结束"
				btone := gx.BadgeNeutral
				switch {
				case s.active:
					label, btone = "进行中", gx.BadgeWarning
				case strings.HasPrefix(s.phase, "失败"):
					label, btone = "失败", gx.BadgeDanger
				case strings.HasPrefix(s.phase, "已取消"):
					label, btone = "已取消", gx.BadgeNeutral
				case strings.HasPrefix(s.phase, "已完成"):
					label, btone = "已完成", gx.BadgeAccent
				}
				gx.Badge(c, label, btone)
				ui.Text(c, s.phase).Bold().Grow(1).Ellipsis()
			})
			if s.detail != "" {
				ui.Wrap(c, s.detail).FontSize(12).Muted()
			}
			if s.active && gx.Button(c.Key("cancel"), "请求取消", gx.ButtonToolbar).Outline().Disabled(!s.cancellable).Clicked() {
				m.requestCancel()
			}
		})
	})
}
func (m *wslStageMonitor) start(p instancePlan, wake func()) {
	m.mu.Lock()
	if m.state.active {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.state = stageSnapshot{title: p.op + "：" + p.name, phase: "检查实例", active: true, cancellable: true}
	m.mu.Unlock()
	go func() {
		defer cancel()
		detail, err := guardWSLSystemChange(func() (string, error) {
			return p.performStage(ctx, lifecycleLocations, lifecycleRun, func(phase string, seal bool) error {
				m.mu.Lock()
				if err := ctx.Err(); err != nil {
					m.mu.Unlock()
					return err
				}
				m.state.phase, m.state.cancellable = phase, !seal
				m.mu.Unlock()
				wake()
				return nil
			})
		})
		m.mu.Lock()
		if ctx.Err() != nil && !errors.Is(err, context.Canceled) {
			err = errors.Join(ctx.Err(), err)
		}
		m.state.active, m.state.cancellable, m.state.detail = false, false, detail
		if err == nil {
			m.state.phase = "已完成"
		} else if errors.Is(err, context.Canceled) {
			m.state.phase = "已取消：" + err.Error()
		} else {
			m.state.phase = "失败：" + err.Error()
		}
		m.mu.Unlock()
		wake()
	}()
}

func (p instancePlan) performStage(ctx context.Context, locations func() (map[string]string, error), run instanceRunner, advance func(string, bool) error) (detail string, err error) {
	backup, target, source := "未生成", "本任务未创建", "本任务未修改源盘或注销源实例"
	defer func() {
		detail = "源实例 " + p.name + "：" + source + "\n备份 " + p.file + "：" + backup
		if p.op == "克隆" {
			detail += "\n目标 " + p.newName + " · " + p.dir + "：" + target
		}
	}()
	check := func() error {
		loc, e := locations()
		if e != nil {
			return e
		}
		if loc[p.name] != p.base || p.base == "" {
			return errors.New("源实例登记已变化")
		}
		for n := range loc {
			if p.op == "克隆" && strings.EqualFold(n, p.newName) {
				return errors.New("目标实例名已注册")
			}
		}
		out, e := run(ctx, "wsl.exe", "--list", "--running", "--quiet")
		if e != nil {
			return e
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.EqualFold(strings.TrimSpace(line), p.name) {
				return errors.New("请先终止源实例")
			}
		}
		return nil
	}
	loc, e := locations()
	if e != nil {
		return "", e
	}
	if e = p.check(loc); e != nil {
		return "", e
	}
	if e = check(); e != nil {
		return "", e
	}
	if e = advance("导出 tar 备份", false); e != nil {
		return "", e
	}
	if e = p.backup(ctx, run); e != nil {
		if ctx.Err() != nil {
			e = errors.Join(ctx.Err(), e)
		}
		return "", e
	}
	backup = "已保存"
	if e = advance("复查实例和路径（备份已保存）", false); e != nil {
		return "", e
	}
	if e = check(); e != nil {
		return "", e
	}
	if p.op == "克隆" {
		if _, e = instancePath(p.dir); e != nil {
			return "", e
		}
		if e = advance("导入克隆（不可取消）", true); e != nil {
			return "", e
		}
		if e = os.Mkdir(p.dir, 0700); e != nil {
			return "", e
		}
		target = "目录已创建并保留；登记状态未确认"
		_, cmdErr := run(ctx, "wsl.exe", "--import", p.newName, p.dir, p.file, "--version", "2")
		loc, readErr := locations()
		if readErr != nil {
			return "", errors.Join(cmdErr, readErr)
		}
		for n, path := range loc {
			if strings.EqualFold(n, p.newName) {
				target = "登记位置：" + path
				if !strings.EqualFold(filepath.Clean(strings.TrimPrefix(path, `\\?\`)), filepath.Clean(p.dir)) {
					return "", errors.Join(cmdErr, errors.New("登记位置与目标不符"))
				}
				return "", cmdErr
			}
		}
		for _, path := range loc {
			if instanceInside(p.dir, path) || instanceInside(strings.TrimPrefix(path, `\\?\`), p.dir) {
				target = "目录与其他登记重叠；已保留"
				return "", errors.Join(cmdErr, errors.New("未找到预期的克隆登记"))
			}
		}
		target = "未登记；目录保留：" + p.dir
		e = pathinfo.RemoveDir(p.dir)
		if e == nil || errors.Is(e, os.ErrNotExist) {
			target = "未登记；无残留目录"
		}
		return "", errors.Join(cmdErr, errors.New("未找到克隆登记"))
	}
	disk, e := instancePath(filepath.Join(strings.TrimPrefix(p.base, `\\?\`), "ext4.vhdx"))
	if e != nil {
		return "", e
	}
	if info, e := os.Stat(disk); e != nil || !info.Mode().IsRegular() {
		return "", errors.New("找不到标准 WSL2 ext4.vhdx")
	}
	if e = advance("原地压缩 VHDX（不可取消）", true); e != nil {
		return "", e
	}
	source = "已尝试原地压缩；未注销，未自动回滚"
	path64 := base64.StdEncoding.EncodeToString([]byte(disk))
	script := fmt.Sprintf("$ErrorActionPreference='Stop'; $p=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s')); if ([Management.Automation.WildcardPattern]::ContainsWildcardCharacters($p)) { throw '压缩路径不能包含通配符' }; Optimize-VHD -Mode Full -Path $p", path64)
	if _, e = run(ctx, `WindowsPowerShell\v1.0\powershell.exe`, "-NoProfile", "-NonInteractive", "-Command", script); e != nil {
		return "", e
	}
	if e = check(); e != nil {
		return "", e
	}
	source = "原地压缩命令成功，源登记位置已复核"
	return "", nil
}
