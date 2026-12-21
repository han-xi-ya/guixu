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
	gx "guixu/internal/ui"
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
	case "导入 tar", "导入 tar.gz", "导入 VHDX":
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

func newWslInstancesWithStage(inv *app.Invalidator, stage *wslStageMonitor, dirty *bool) func(ui.C) {
	var list ipJob[map[string]string]
	var job ipJob[string]
	var form instancePlan
	var pending *instancePlan
	var phrase, msg string
	var history wslExports
	panel := newWslFactsPanel(inv)
	var paths instancePathPicker
	groups := []struct {
		label   string
		actions []string
	}{
		{"日常使用", []string{"打开终端", "打开文件夹", "启动", "设为默认"}},
		{"备份", []string{"导出 tar", "导出 tar.gz", "导出 VHDX"}},
		{"存储管理", []string{"移动", "克隆", "压缩"}},
		{"停止与移除", []string{"重启", "终止", "注销"}},
	}
	group := 0
	var stageActive bool
	return func(c ui.C) {
		if dirty != nil && *dirty {
			*dirty = false
			list.restart(inv.Invalidate, time.Minute, func(context.Context) (map[string]string, error) { return lifecycleLocations() })
			panel.recheck()
		}
		list.poll()
		wasJob := job.done != nil
		job.poll()
		wasStage := stageActive
		stageActive = stage.snapshot().active
		if (wasJob && job.done == nil) || (wasStage && !stageActive) {
			// 动作落定：动作前抓的实例清单与实例详情都按旧现场作废，立刻各重探一次——
			// 运行状态自动跟上实测，不逼人手点刷新；手动刷新钮保留兜底。
			list.restart(inv.Invalidate, time.Minute, func(context.Context) (map[string]string, error) { return lifecycleLocations() })
			panel.recheck()
		}
		panel.frame()
		names := make([]string, 0, len(list.value))
		for n := range list.value {
			names = append(names, n)
		}
		slices.Sort(names)
		busy := pending != nil || list.done != nil || job.done != nil || paths.busy || stage.snapshot().active
		managementSection(c, "本机发行版", func() {
			ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				if list.done != nil {
					gx.Badge(c, "正在经本机 wsl.exe 读取发行版现状…", gx.BadgeNeutral)
				} else if list.status == "已完成" {
					gx.Badge(c, fmt.Sprintf("%d 个发行版", len(names)), gx.BadgeNeutral)
				}
				ui.Spacer(c).Grow(1)
				if gx.Button(c.Key("refresh"), "刷新已注册实例", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() || list.status == "" {
					list.start(inv.Invalidate, time.Minute, func(context.Context) (map[string]string, error) { return lifecycleLocations() })
					form.selectInstance("", "")
					msg = ""
					busy = true
					panel.recheck()
				}
			})
			if list.done == nil && list.status != "" && list.status != "已完成" {
				if strings.HasPrefix(list.status, "失败") {
					ui.Wrap(c, list.status).Color(c.Theme().Danger)
				} else {
					ui.Wrap(c, list.status).Muted()
				}
			}
			if list.status == "已完成" && len(names) == 0 {
				wslCallout(c.Key("empty"), wslToneNeutral, func(c ui.C) {
					ui.Wrap(c, "WSL 已安装但还没有发行版 —— 到「添加实例」页挑一个来源（官方商店 / tar / VHDX 盘）。").FontSize(12)
				})
			}
			if len(names) > 0 {
				ui.Container(c.Key("distro-table")).FillWidth().Children(func() {
					wide := c.AtLeast(ui.Width(760))
					if wide {
						ui.Row(c.Key("th")).FillWidth().Gap(8).PadX(8).PadY(4).Radius(6).Background(c.Theme().Muted).Items(ui.Center).Children(func() {
							ui.Text(c, "发行版").FontSize(11).Muted().Width(160)
							ui.Text(c, "状态").FontSize(11).Muted().Width(84)
							ui.Text(c, "版本").FontSize(11).Muted().Width(64)
							ui.Text(c, "路径").FontSize(11).Muted().Grow(1)
							ui.Text(c, "操作").FontSize(11).Muted().Width(300).Shrink(0)
						})
					}
					for idx, n := range names {
						if idx > 0 {
							ui.Divider(c).FillWidth()
						}
						selected := n == form.name
						fact, hasFact := panel.fact(n)
						rk := c.Key("d:" + n)
						if wide {
							row := ui.Row(rk).FillWidth().Items(ui.Center).Gap(8).PadX(8).PadY(6)
							if selected {
								row = row.Background(c.Theme().Primary.WithAlpha(0.08).Over(c.Theme().Card))
							}
							row.Children(func() {
								ui.Flow(rk.Key("name-col")).Width(160).Gap(4).Items(ui.Center).Children(func() {
									ui.Text(rk, n).Bold().Mono().Ellipsis()
									if hasFact && fact.isDefault {
										gx.Badge(rk, "默认", gx.BadgeAccent)
									}
								})
								ui.Column(rk.Key("state-col")).Width(84).Children(func() {
									if hasFact {
										if fact.running {
											gx.Badge(rk, "运行中", gx.BadgeAccent)
										} else {
											gx.Badge(rk, "已停止", gx.BadgeNeutral)
										}
									} else {
										ui.Text(rk, "—").Muted()
									}
								})
								ui.Column(rk.Key("ver-col")).Width(64).Children(func() {
									if hasFact && fact.generation != "" {
										ui.Text(rk, fact.generation).Mono().FontSize(12)
									} else {
										ui.Text(rk, "—").Muted()
									}
								})
								ui.Text(rk, list.value[n]).FontSize(12).Muted().Mono().Grow(1).Shrink(1).Ellipsis()
								ui.Flow(rk.Key("row-ops")).Width(300).Shrink(0).Gap(4).Items(ui.Center).Children(func() {
									for _, q := range []struct {
										label, op string
										danger    bool
									}{
										{"终端", "打开终端", false},
										{"导出", "导出 tar.gz", false},
										{"重启", "重启", false},
										{"注销", "注销", true},
									} {
										b := gx.Button(rk.Key("q:"+q.op), q.label, gx.ButtonInline)
										if q.danger {
											b = b.DestructiveOutline()
										} else {
											b = b.Outline()
										}
										if b.Disabled(busy).Clicked() && (!selected || form.op != q.op) {
											if !selected {
												form.selectInstance(n, list.value[n])
											}
											form.selectOperation(q.op)
											msg = ""
										}
									}
									more := "更多"
									if selected {
										more = "收起"
									}
									if gx.Button(rk.Key("manage"), more, gx.ButtonInline).Outline().Disabled(busy).Clicked() {
										if selected {
											form.selectInstance("", "")
										} else {
											form.selectInstance(n, list.value[n])
										}
										msg = ""
									}
								})
							})
						} else {
							row := ui.Column(rk).FillWidth().Gap(4).Pad(8)
							if selected {
								row = row.Background(c.Theme().Primary.WithAlpha(0.08).Over(c.Theme().Card))
							}
							row.Children(func() {
								ui.Flow(rk.Key("head")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
									ui.Text(rk, n).Bold().Mono()
									if hasFact && fact.isDefault {
										gx.Badge(rk, "默认", gx.BadgeAccent)
									}
									if hasFact {
										if fact.running {
											gx.Badge(rk, "运行中", gx.BadgeAccent)
										} else {
											gx.Badge(rk, "已停止", gx.BadgeNeutral)
										}
										if fact.generation != "" {
											gx.Badge(rk, fact.generation, gx.BadgeNeutral)
										}
									}
									manageLabel := "操作"
									if selected {
										manageLabel = "收起"
									}
									if gx.Button(rk.Key("manage"), manageLabel, gx.ButtonInline).Outline().Disabled(busy).Clicked() {
										if selected {
											form.selectInstance("", "")
										} else {
											form.selectInstance(n, list.value[n])
										}
										msg = ""
									}
								})
								ui.Wrap(rk, list.value[n]).FontSize(12).Muted().Mono().Ellipsis()
							})
						}
						if !selected {
							continue
						}
						ek := c.Key("edit:" + n)
						ui.Column(ek).FillWidth().Gap(8).Pad(10).Radius(8).Background(c.Theme().Muted).Border(1, c.Theme().Border).Children(func() {
							prevGroup := group
							ui.Tabs(ek.Key("groups"), &group, []int{0, 1, 2, 3}, func(i int) string { return groups[i].label }).Line().Disabled(busy)
							if group != prevGroup {
								msg = ""
								form.selectOperation("")
							}
							ui.Flow(ek.Key("actions")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
								for _, op := range groups[group].actions {
									b := gx.Button(ek.Key("o:"+op), op, gx.ButtonInline)
									if form.op != op {
										b = b.Outline()
									}
									if b.Disabled(busy).Clicked() && form.op != op {
										form.selectOperation(op)
										msg = ""
									}
								}
							})
							if form.op == "" {
								ui.Wrap(ek, "选择上面的动作后填写参数并预览。").FontSize(12).Muted()
							} else {
								fk := ek.Key("form:" + form.op)
								ui.Column(fk).FillWidth().Gap(6).Pad(8).Radius(6).Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
									ui.Text(fk, "准备操作："+form.op).Bold()
									if form.op == "克隆" {
										wslField(fk.Key("new"), "新实例名", &form.newName, "Ubuntu-copy", 0)
									}
									if form.needsDir() {
										wslField(fk.Key("dir"), "目标目录（必须不存在）", &form.dir, `D:\WSL\Ubuntu-copy`, 0)
									}
									if form.needsFile() {
										wslField(fk.Key("archive"), "归档完整路径（注销、克隆、压缩会先创建 tar 备份）", &form.file, `D:\Backup\ubuntu.tar`, 0)
									}
									ui.Flow(fk.Key("pick")).FillWidth().Gap(6).Children(func() {
										paths.buttons(fk, inv, &form, busy, &msg)
									})
									if gx.Button(fk.Key("preview"), "预览操作", gx.ButtonToolbar).Disabled(busy || paths.busy || form.op == "").Clicked() {
										if e := form.check(list.value); e != nil {
											msg = e.Error()
										} else {
											snapshot := form
											pending = &snapshot
											phrase, msg = "", ""
										}
									}
								})
							}
							if msg != "" {
								ui.Wrap(ek, msg).FontSize(12).Color(c.Theme().Danger)
							}
							ui.Divider(ek).FillWidth()
							ui.Text(ek, "实例详情").FontSize(12).Bold()
							if hasFact {
								panel.details(ek, fact)
							} else if fail := panel.failure(); fail != "" {
								ui.Wrap(ek, fail).FontSize(12).Color(c.Theme().Danger)
							} else {
								ui.Wrap(ek, "正在读取实例详情…").FontSize(12).Muted()
							}
						})
					}
				})
			}
			if form.name == "" && len(names) > 0 {
				ui.Wrap(c, "点「操作」展开发行版的动作与详情。").FontSize(12).Muted()
			}
		})
		if pending != nil {
			p := *pending
			managementSection(c, "执行前确认", func() {
				switch wslPlanConfirm(c, p, &phrase) {
				case wslPlanCancel:
					pending = nil
				case wslPlanExecute:
					pending = nil
					if p.op != "打开终端" && p.op != "打开文件夹" {
						form.selectInstance("", "")
					}
					if p.staged() {
						stage.start(p, inv.Invalidate)
					} else {
						job.start(inv.Invalidate, 24*time.Hour, func(ctx context.Context) (string, error) {
							result, err := p.execute(ctx)
							if err == nil && p.exporting() {
								inv.Post(func() { history.record(p.name, p.file) })
							}
							return result, err
						})
					}
				}
			})
		}
		if job.status != "" || job.value != "" {
			tone := wslToneNeutral
			switch {
			case strings.HasPrefix(job.status, "失败"):
				tone = wslToneDanger
			case job.status == "已完成":
				tone = wslToneAccent
			}
			wslCallout(c.Key("job"), tone, func(c ui.C) {
				if job.status != "" {
					switch {
					case job.status == "正在执行…":
						gx.Badge(c, "任务进行中", gx.BadgeWarning)
					case job.status == "已完成":
						gx.Badge(c, "已完成", gx.BadgeAccent)
					case strings.HasPrefix(job.status, "失败"):
						gx.Badge(c, "失败", gx.BadgeDanger)
					default:
						wslStatusBadge(c, job.status)
					}
				}
				if strings.HasPrefix(job.status, "失败") {
					ui.Wrap(c, job.status).FontSize(12).Color(c.Theme().Danger)
				}
				if job.value != "" {
					ui.Wrap(c, job.value).FontSize(12)
				}
				if job.cancel != nil && gx.Button(c.Key("stop"), "请求取消", gx.ButtonToolbar).Outline().Clicked() {
					job.cancel()
				}
			})
		}
		history.view(c)
	}
}
