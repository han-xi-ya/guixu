package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/fileinfo"
	"guixu/internal/platform/windows/pathinfo"
)

type instancePlan struct{ op, name, base, newName, dir, file string }

func (p *instancePlan) selectInstance(name, base string) {
	*p = instancePlan{name: name, base: base}
}

func (p *instancePlan) selectOperation(op string) {
	*p = instancePlan{name: p.name, base: p.base, op: op}
}

var instanceID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")

func (p instancePlan) importing() bool {
	return p.op == "导入 tar" || p.op == "导入 tar.gz" || p.op == "导入 VHDX"
}
func (p instancePlan) exporting() bool {
	return p.op == "导出 tar" || p.op == "导出 tar.gz" || p.op == "导出 VHDX"
}
func (p instancePlan) extension() string {
	switch p.op {
	case "导入 tar.gz", "导出 tar.gz":
		return "tar.gz"
	case "导入 VHDX", "导出 VHDX":
		return "vhdx"
	default:
		return "tar"
	}
}
func (p instancePlan) accepts(path string) bool {
	return strings.HasSuffix(strings.ToLower(filepath.Base(path)), "."+p.extension())
}
func (p instancePlan) needsDir() bool { return p.importing() || p.op == "克隆" || p.op == "移动" }
func (p instancePlan) needsFile() bool {
	return p.importing() || p.exporting() || p.op == "注销" || p.staged()
}
func (p instancePlan) subject() string {
	if p.importing() {
		return p.newName
	}
	return p.name
}

func instancePath(raw string) (string, error) {
	s := filepath.FromSlash(raw)
	v := filepath.VolumeName(s)
	if len(v) != 2 || v[1] != ':' || !filepath.IsAbs(s) || filepath.Clean(s) != s || len(s) <= 3 {
		return "", errors.New("请输入本地盘符下的完整规范路径（不能是根目录）")
	}
	for _, part := range strings.Split(s[3:], `\`) {
		stem, _, _ := strings.Cut(part, ".")
		if !filepath.IsLocal(strings.TrimRight(stem, " ")) {
			return "", errors.New("路径含保留设备名")
		}
		if !filepath.IsLocal(part) || strings.ContainsAny(part, `<>:"|?*`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.IndexFunc(part, func(r rune) bool { return r < 32 }) >= 0 {
			return "", errors.New("路径含无效或保留的名称")
		}
	}
	fixed, err := fileinfo.IsFixed(s[:3])
	if err != nil || !fixed {
		return "", errors.New("仅支持本机固定磁盘")
	}
	for path := s; len(path) > 3; path = filepath.Dir(path) {
		attr, err := fileinfo.Attributes(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if attr&fileinfo.ReparsePoint != 0 {
			return "", errors.New("路径不可经过重解析点")
		}
	}
	return s, nil
}
func instanceInside(path, base string) bool {
	base = strings.TrimPrefix(base, `\\?\`)
	rel, err := filepath.Rel(base, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
func (p instancePlan) check(loc map[string]string) error {
	if !p.importing() && (p.name == "" || strings.HasPrefix(p.name, "-") || loc[p.name] == "" || loc[p.name] != p.base) {
		return errors.New("所选实例已变化，请刷新")
	}
	if p.importing() || p.op == "克隆" {
		if !instanceID.MatchString(p.newName) || !filepath.IsLocal(p.newName) || strings.HasSuffix(p.newName, ".") {
			return errors.New("新实例名需以字母或数字开头，只含字母、数字、点、下划线或连字符")
		}
		for n := range loc {
			if strings.EqualFold(n, p.newName) {
				return errors.New("新实例名已注册")
			}
		}
	}
	for _, item := range []struct {
		enabled bool
		raw     string
		dir     bool
	}{{p.needsDir(), p.dir, true}, {p.needsFile(), p.file, false}} {
		if !item.enabled {
			continue
		}
		path, err := instancePath(item.raw)
		if err != nil {
			return err
		}
		for _, base := range loc {
			if instanceInside(path, base) || (item.dir && instanceInside(strings.TrimPrefix(base, `\\?\`), path)) {
				return errors.New("路径与已注册实例重叠")
			}
		}
		parent, err := os.Stat(filepath.Dir(path))
		if err != nil {
			return err
		}
		if !parent.IsDir() {
			return errors.New("父目录不是文件夹")
		}
		info, err := os.Lstat(path)
		if !item.dir && p.importing() {
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return errors.New("导入源必须是非空普通文件")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return errors.New("为防止覆盖，输出文件或目标目录必须不存在")
		}
	}
	if p.needsFile() {
		if !p.accepts(p.file) {
			return fmt.Errorf("请选择 .%s 文件", p.extension())
		}
		if p.needsDir() && instanceInside(p.file, p.dir) {
			return errors.New("归档不能位于目标目录内")
		}
	}
	return nil
}

// Export in a private sibling directory. MoveFile never replaces an existing destination.
func (p instancePlan) backup(ctx context.Context, run instanceRunner) error {
	tmp, err := os.MkdirTemp(filepath.Dir(p.file), ".guixu-wsl-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	part := filepath.Join(tmp, filepath.Base(p.file))
	args := []string{"--export", p.name, part}
	if p.op == "导出 VHDX" {
		args = append(args, "--vhd")
	} else if p.op == "导出 tar.gz" {
		args = append(args, "--format", "tar.gz")
	}
	if _, err = run(ctx, "wsl.exe", args...); err != nil {
		if cleanup := os.Remove(part); cleanup != nil && !errors.Is(cleanup, os.ErrNotExist) {
			return fmt.Errorf("%w；临时文件 %s 清理失败：%v", err, part, cleanup)
		}
		return err
	}
	info, err := os.Stat(part)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		if err := os.Remove(part); err != nil {
			return fmt.Errorf("空归档 %s 清理失败：%w", part, err)
		}
		return errors.New("导出为空，未继续")
	}
	if err := pathinfo.MoveNew(part, p.file); err != nil {
		return fmt.Errorf("归档保留在 %s：%w", part, err)
	}
	return nil
}
func (p instancePlan) execute(ctx context.Context) (string, error) {
	loc, err := lifecycleLocations()
	if err != nil {
		return "", err
	}
	if err = p.check(loc); err != nil {
		return "", err
	}
	run := func(args ...string) (string, error) { return lifecycleRun(ctx, "wsl.exe", args...) }
	stopped := func() error {
		out, e := run("--list", "--running", "--quiet")
		if e != nil {
			return e
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.EqualFold(strings.TrimSpace(line), p.name) {
				return errors.New("请先保存工作并终止所选实例")
			}
		}
		return nil
	}
	switch p.op {
	case "打开终端", "打开文件夹", "重启":
		return wslInstanceAction(ctx, p.op, p.name, p.base)
	case "启动":
		return run("--distribution", p.name, "--exec", "/bin/sh", "-c", "nohup sleep infinity </dev/null >/dev/null 2>&1 &")
	case "终止":
		return run("--terminate", p.name)
	case "设为默认":
		return run("--set-default", p.name)
	}
	if !p.importing() {
		if err = stopped(); err != nil {
			return "", err
		}
	}
	if p.needsFile() && !p.importing() {
		if err = p.backup(ctx, lifecycleRun); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	switch p.op {
	case "导出 tar", "导出 tar.gz", "导出 VHDX":
		return "已保存：" + p.file, nil
	case "注销":
		current, e := lifecycleLocations()
		if e != nil {
			return "", e
		}
		if current[p.name] != p.base {
			return "", errors.New("实例已变化，保留备份并中止注销")
		}
		if e = stopped(); e != nil {
			return "", e
		}
		return run("--unregister", p.name)
	case "移动":
		return run("--manage", p.name, "--move", p.dir)
	case "导入 tar", "导入 VHDX":
		if err = os.Mkdir(p.dir, 0700); err != nil {
			return "", err
		}
		args := []string{"--import", p.newName, p.dir, p.file, "--version", "2"}
		if p.op == "导入 VHDX" {
			args = append(args, "--vhd")
		}
		return run(args...)
	}
	return "", errors.New("未知操作")
}

func newWslInstancesWithStage(inv *app.Invalidator, stage *wslStageMonitor) func(ui.C) {
	var list ipJob[map[string]string]
	var job ipJob[string]
	var form instancePlan
	var pending *instancePlan
	var phrase, msg string
	var history wslExports
	facts, factsRecheck := newDistroFactsView(inv)
	var paths instancePathPicker
	groups := []struct {
		label   string
		actions []string
	}{
		{"日常使用", []string{"打开终端", "打开文件夹", "启动", "设为默认"}},
		{"备份与导入", []string{"导出 tar", "导出 tar.gz", "导出 VHDX", "导入 tar", "导入 tar.gz", "导入 VHDX"}},
		{"存储管理", []string{"移动", "克隆", "压缩"}},
		{"停止与移除", []string{"重启", "终止", "注销"}},
	}
	group := 0
	var stageActive bool
	return func(c ui.C) {
		list.poll()
		wasJob := job.done != nil
		job.poll()
		wasStage := stageActive
		stageActive = stage.snapshot().active
		if (wasJob && job.done == nil) || (wasStage && !stageActive) {
			// 动作落定：动作前抓的实例清单与实例详情都按旧现场作废，立刻各重探一次——
			// 运行状态自动跟上实测，不逼人手点刷新；手动刷新钮保留兜底。
			list.restart(inv.Invalidate, time.Minute, func(context.Context) (map[string]string, error) { return lifecycleLocations() })
			factsRecheck()
		}
		busy := pending != nil || list.done != nil || job.done != nil || paths.busy || stage.snapshot().active
		managementSection(c, "发行版实例", func() {
			if ui.Button(c.Key("refresh"), "刷新已注册实例").Disabled(busy).Clicked() || list.status == "" {
				list.start(inv.Invalidate, time.Minute, func(context.Context) (map[string]string, error) { return lifecycleLocations() })
				form.selectInstance("", "")
				msg = ""
				busy = true
			}
			ui.Wrap(c, list.status)
			names := make([]string, 0, len(list.value))
			for n := range list.value {
				names = append(names, n)
			}
			slices.Sort(names)
			for _, n := range names {
				if ui.Button(c.Key("d:"+n), n).Disabled(busy || n == form.name).Clicked() {
					form.selectInstance(n, list.value[n])
					msg = ""
				}
			}
			if form.name != "" {
				ui.Wrap(c, "当前发行版："+form.name+"  "+form.base)
			} else if list.status == "已完成" && len(names) == 0 {
				ui.Wrap(c, "本机还没有发行版。可到「控制台与安装」安装，或在「备份与导入」恢复归档。")
			} else if len(names) > 0 {
				ui.Wrap(c, "先选择要操作的发行版。导入备份不需要选择。")
			}
			ui.Flow(c.Key("groups")).Gap(6).Children(func() {
				for i, g := range groups {
					if ui.Button(c.KeyInt(i), g.label).Outline().Disabled(busy || i == group).Clicked() {
						group, msg = i, ""
						form.selectOperation("")
					}
				}
			})
			ui.Flow(c.Key("actions")).Gap(6).Children(func() {
				for _, op := range groups[group].actions {
					importing := (instancePlan{op: op}).importing()
					if ui.Button(c.Key("o:"+op), op).Disabled(busy || form.op == op || (!importing && form.name == "")).Clicked() {
						form.selectOperation(op)
						msg = ""
					}
				}
			})
			if form.op == "" || pending != nil {
				return
			}
			c := c.Key("form:" + form.op)
			ui.Wrap(c, "准备操作："+form.op)
			if form.importing() || form.op == "克隆" {
				ui.TextField(c.Key("new"), &form.newName, "新实例名", "Ubuntu-copy")
			}
			if form.needsDir() {
				ui.TextField(c.Key("dir"), &form.dir, "目标目录（必须不存在）", `D:\WSL\Ubuntu-copy`)
			}
			if form.needsFile() {
				ui.TextField(c.Key("archive"), &form.file, "归档完整路径（注销、克隆、压缩会先创建 tar 备份）", `D:\Backup\ubuntu.tar`)
			}
			paths.buttons(c, inv, &form, busy, &msg)
			if ui.Button(c.Key("preview"), "预览操作").Disabled(busy || paths.busy || form.op == "").Clicked() {
				if e := form.check(list.value); e != nil {
					msg = e.Error()
				} else {
					snapshot := form
					pending = &snapshot
					phrase, msg = "", ""
				}
			}
			ui.Wrap(c, msg)
		})
		if pending != nil {
			p := *pending
			managementSection(c, "执行前确认", func() {
				detail := p.op + "：" + p.subject()
				if !p.importing() {
					detail += "\n实例目录：" + p.base
				}
				if p.needsDir() {
					detail += "\n目标目录：" + p.dir
				}
				if p.op == "克隆" {
					detail += "\n克隆名：" + p.newName
				}
				if p.needsFile() {
					detail += "\n归档：" + p.file
				}
				ui.Wrap(c, detail)
				switch p.op {
				case "打开终端", "打开文件夹":
					ui.Wrap(c, "访问所选发行版可能会启动它。")
				case "重启", "终止":
					ui.Wrap(c, "此操作会中断所选发行版的全部进程，请先保存工作。其他发行版不会被终止。")
				case "注销", "移动":
					ui.Wrap(c, "注销会在备份成功后永久删除实例；移动前请独立备份。取消不会回滚已完成的步骤。")
				case "克隆", "压缩":
					ui.Wrap(c, "检查和备份阶段可取消；进入导入或原地压缩后不可取消。已生成的备份将保留。")
				}
				want := p.op + " " + p.subject()
				ui.TextField(c.Key("phrase"), &phrase, "输入确认文字："+want, "")
				if ui.Button(c.Key("back"), "取消预览").Clicked() {
					pending = nil
				} else if ui.Button(c.Key("go"), "执行已预览的操作").Disabled(phrase != want).Clicked() {
					pending = nil
					// Capture the plan, not the editable form. Record completion even
					// if the user has navigated away before the next frame.
					if p.op != "打开终端" && p.op != "打开文件夹" {
						list.value = nil
						form.selectInstance("", "")
					}
					if p.staged() {
						stage.start(p, inv.Invalidate)
						return
					}
					job.start(inv.Invalidate, 24*time.Hour, func(ctx context.Context) (string, error) {
						result, err := p.execute(ctx)
						if err == nil && p.exporting() {
							inv.Post(func() { history.record(p.name, p.file) })
						}
						return result, err
					})
				}
			})
		}
		if job.cancel != nil && ui.Button(c.Key("stop"), "请求取消").Clicked() {
			job.cancel()
		}
		ui.Wrap(c, job.status+" "+job.value)
		history.view(c.Key("export-history"))
		facts(c.Key("distro-facts"))
	}
}
