package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/sysdir"
	gx "guixu/internal/ui"
)

type wcfgField struct {
	section, key, label string
	valid               *regexp.Regexp
}

var wcfgHost = []wcfgField{
	{"wsl2", "memory", "内存上限（如 4GB）", regexp.MustCompile(`(?i)^[1-9][0-9]{0,6}(MB|GB)$`)},
	{"wsl2", "processors", "处理器数量", regexp.MustCompile(`^[1-9][0-9]{0,3}$`)},
	{"wsl2", "swap", "交换空间（如 0 或 2GB）", regexp.MustCompile(`(?i)^(0|[0-9]{1,7}(MB|GB))$`)},
	{"wsl2", "networkingMode", "网络模式（nat / mirrored / none / virtioproxy / bridged）", regexp.MustCompile(`^(nat|mirrored|none|virtioproxy|bridged)$`)},
}
var wcfgGuest = []wcfgField{
	{"boot", "systemd", "启用 systemd（true / false）", regexp.MustCompile(`^(true|false)$`)},
	{"user", "default", "默认 Linux 用户", regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}[$]?$`)},
	{"network", "generateResolvConf", "生成 DNS 配置（true / false）", regexp.MustCompile(`^(true|false)$`)},
}
var wcfgName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_. -]{0,127}$`)
var wcfgIdent = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

const wcfgLimit = 64 << 10

type wcfgDoc struct {
	target, raw, backup string
	exists              bool
}

func (d wcfgDoc) fields() []wcfgField {
	if d.target != "" {
		return wcfgGuest
	}
	return wcfgHost
}

// Only edit a supported literal value. Keep unknown settings, comments and line endings.
func wcfgUpdate(d wcfgDoc, f wcfgField, value string) (string, string, error) {
	if !utf8.ValidString(d.raw) || strings.ContainsRune(d.raw, 0) {
		return "", "", errors.New("配置不是 UTF-8 文本")
	}
	body := strings.TrimPrefix(d.raw, "\ufeff")
	lines := strings.Split(body, "\n")
	section := ""
	head, key := -1, -1
	old := ""
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if strings.HasPrefix(s, "[") {
			name, tail, ok := strings.Cut(s[1:], "]")
			tail = strings.TrimSpace(tail)
			if !ok || !wcfgIdent.MatchString(name) || (tail != "" && tail[0] != ';' && tail[0] != '#') {
				return "", "", fmt.Errorf("第 %d 行节头无效", i+1)
			}
			section = strings.ToLower(name)
			if section == f.section {
				if head >= 0 {
					return "", "", errors.New("目标节重复")
				}
				head = i
			}
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		k = strings.TrimSpace(k)
		if !ok || !wcfgIdent.MatchString(k) || section == "" {
			return "", "", fmt.Errorf("第 %d 行不是节内键值", i+1)
		}
		if section == f.section && strings.EqualFold(k, f.key) {
			if key >= 0 {
				return "", "", errors.New("目标键重复")
			}
			key = i
			if j := strings.IndexAny(v, "#;"); j >= 0 {
				v = v[:j]
			}
			old = strings.TrimSpace(v)
		}
	}
	if value == "" {
		return old, d.raw, nil
	}
	if !f.valid.MatchString(value) {
		return old, "", errors.New("值与字段格式不符")
	}
	eol := "\n"
	if strings.Contains(body, "\r\n") {
		eol = "\r\n"
	}
	switch {
	case key >= 0:
		line := lines[key]
		pos := strings.IndexByte(line, '=') + 1
		rest := line[pos:]
		end := len(strings.TrimSuffix(rest, "\r"))
		if j := strings.IndexAny(rest, "#;"); j >= 0 {
			end = j
		}
		part := rest[:end]
		start := len(part) - len(strings.TrimLeft(part, " \t"))
		stop := len(strings.TrimRight(part, " \t"))
		if stop < start {
			stop = start
		}
		lines[key] = line[:pos] + part[:start] + value + rest[stop:]
		body = strings.Join(lines, "\n")
	case head >= 0:
		line := f.key + "=" + value
		if head < len(lines)-1 {
			line += strings.TrimSuffix(eol, "\n")
		}
		lines[head] = strings.TrimSuffix(lines[head], "\r") + eol + line
		body = strings.Join(lines, "\n")
	default:
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += eol
		}
		body += "[" + f.section + "]" + eol + f.key + "=" + value + eol
	}
	if strings.HasPrefix(d.raw, "\ufeff") {
		body = "\ufeff" + body
	}
	if len(body) > wcfgLimit {
		return old, "", errors.New("配置超过 64 KiB")
	}
	return old, body, nil
}

func wcfgPath() (string, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(home, ".wslconfig"), nil
}

func wcfgCmd(ctx context.Context, target, script, input string, args ...string) (string, error) {
	if !wcfgName.MatchString(target) {
		return "", errors.New("发行版名称格式无效")
	}
	dir, e := sysdir.System()
	if e != nil {
		return "", e
	}
	a := []string{"--distribution", target, "--user", "root", "--exec", "/bin/sh", "-c", "set -eu; export PATH=/usr/sbin:/usr/bin:/sbin:/bin; " + script, "guixu"}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "wsl.exe"), append(a, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout = &out
	if e := cmd.Run(); e != nil {
		return "", fmt.Errorf("发行版操作失败（%w）；请检查文件类型、权限、用户名以及配置是否已变化", e)
	}
	return out.String(), nil
}

const wcfgGuard = `p=/etc/wsl.conf; test ! -L "$p"; if test -e "$p"; then test -f "$p"; fi; `

func wcfgRead(ctx context.Context, target string) (wcfgDoc, error) {
	d := wcfgDoc{target: target}
	if target != "" {
		s, e := wcfgCmd(ctx, target, wcfgGuard+`if test -e "$p"; then printf +; head -c 65537 "$p"; else printf '%s' -; fi`, "")
		if e != nil {
			return d, e
		}
		if s != "-" {
			if !strings.HasPrefix(s, "+") {
				return d, errors.New("读取结果异常")
			}
			d.exists = true
			d.raw = s[1:]
		}
	} else {
		p, e := wcfgPath()
		if e != nil {
			return d, e
		}
		info, e := os.Lstat(p)
		if os.IsNotExist(e) {
			return d, nil
		}
		if e != nil {
			return d, e
		}
		if !info.Mode().IsRegular() {
			return d, errors.New("配置不是普通文件")
		}
		f, e := os.Open(p)
		if e != nil {
			return d, e
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, wcfgLimit+1))
		if e != nil {
			return d, e
		}
		d.raw = string(b)
		d.exists = true
	}
	if len(d.raw) > wcfgLimit {
		return d, errors.New("配置超过 64 KiB")
	}
	return d, nil
}

const wcfgInstall = wcfgGuard + `
if test -n "$2"; then id -u "$2" >/dev/null; fi
check() { if test "$1" = missing; then test ! -e "$p"; else h=$(sha256sum "$p"); test "${h%% *}" = "$1"; fi; }
check "$1"
tmp=$(mktemp /etc/.guixu-wsl.XXXXXX)
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
b=''
if test "$1" != missing; then
 b=$(mktemp /etc/wsl.conf.guixu.bak.XXXXXX); cp --preserve=mode,ownership "$p" "$b"
 chmod --reference="$p" "$tmp"; chown --reference="$p" "$tmp"
 check "$1"; mv -T "$tmp" "$p"
else chmod 644 "$tmp"; ln "$tmp" "$p"; fi
printf '%s' "$b"`

func wcfgSave(ctx context.Context, d wcfgDoc, f wcfgField, v string) (wcfgDoc, error) {
	_, body, e := wcfgUpdate(d, f, v)
	if e != nil {
		return d, e
	}
	if body == d.raw {
		return d, errors.New("没有变化")
	}
	current, e := wcfgRead(ctx, d.target)
	if e != nil {
		return d, e
	}
	if current.raw != d.raw || current.exists != d.exists {
		return d, errors.New("原配置已变化，请重新读取")
	}
	if d.target != "" {
		hash := "missing"
		if d.exists {
			hash = fmt.Sprintf("%x", sha256.Sum256([]byte(d.raw)))
		}
		user := ""
		if f.section == "user" {
			user = v
		}
		d.backup, e = wcfgCmd(ctx, d.target, wcfgInstall, body, hash, user)
	} else {
		p, err := wcfgPath()
		if err != nil {
			return d, err
		}
		stage := func(pattern, content string) (string, error) {
			file, err := os.CreateTemp(filepath.Dir(p), pattern)
			if err != nil {
				return "", err
			}
			name := file.Name()
			_, err = file.WriteString(content)
			if err == nil {
				err = file.Sync()
			}
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
			if err != nil {
				os.Remove(name)
			}
			return name, err
		}
		tmp, err := stage(".guixu-wsl-*", body)
		if err != nil {
			return d, err
		}
		defer os.Remove(tmp)
		if d.exists {
			d.backup, e = stage(".wslconfig.guixu.bak-*", d.raw)
			if e == nil {
				again, err := wcfgRead(ctx, "")
				if err != nil || !again.exists || again.raw != d.raw {
					return d, errors.New("写入前配置已变化，请重新读取")
				}
				e = os.Rename(tmp, p)
			}
		} else {
			e = os.Link(tmp, p)
		}
	}
	if e != nil {
		return d, e
	}
	next, e := wcfgRead(ctx, d.target)
	if e != nil || !next.exists || next.raw != body {
		return d, fmt.Errorf("写后复核失败；备份：%s", d.backup)
	}
	next.backup = d.backup
	return next, nil
}

// A list failure (including output that is not a registered distro) is never
// evidence that no distributions are running. Listing does not enter the guest.
func wcfgRunning(ctx context.Context, run removalRun, locations func() (map[string]string, error)) ([]string, error) {
	out, err := run(ctx, "wsl.exe", "--list", "--running", "--quiet")
	if err != nil {
		return nil, fmt.Errorf("无法列出运行实例：%w", err)
	}
	if out == "" {
		return nil, nil
	}
	known, err := locations()
	if err != nil {
		return nil, fmt.Errorf("无法核对实例登记：%w", err)
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSuffix(line, "\r")
		if _, ok := known[name]; !ok || name == "" {
			return nil, errors.New("运行清单与登记不符，不能确认影响范围")
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func wcfgShutdown(ctx context.Context, preview []string, run removalRun, locations func() (map[string]string, error)) (string, error) {
	return guardWSLSystemChange(func() (string, error) {
		now, err := wcfgRunning(ctx, run, locations)
		if err != nil {
			return "", err
		}
		if len(preview) == 0 || !slices.Equal(preview, now) {
			return "", errors.New("运行清单为空或已变化，未执行关闭；请重新预览")
		}
		_, commandErr := run(ctx, "wsl.exe", "--shutdown")
		left, readErr := wcfgRunning(ctx, run, locations)
		var problems []error
		if commandErr != nil {
			problems = append(problems, fmt.Errorf("关闭命令失败：%w", commandErr))
		}
		switch {
		case readErr != nil:
			problems = append(problems, fmt.Errorf("关停后状态未知：%w", readErr))
		case len(left) != 0:
			problems = append(problems, fmt.Errorf("回读仍在运行：%s", strings.Join(left, "、")))
		case commandErr != nil:
			problems = append(problems, errors.New("回读：当前用户已无运行实例"))
		}
		if err := errors.Join(problems...); err != nil {
			return "", err
		}
		return "回读：当前用户已无运行实例。未重启实例，也未验证下次启动的配置。", nil
	})
}

func newWslConfigView(inv *app.Invalidator) func(ui.C) {
	var job ipJob[wcfgDoc]
	var doc wcfgDoc
	var name, value, notice string
	var loaded, confirm, guest bool
	var saving bool
	var preview ipJob[[]string]
	var stop ipJob[string]
	idx := 0
	started := false
	startRead := func(target string) {
		loaded = false
		notice = ""
		saving = false
		job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (wcfgDoc, error) { return wcfgRead(ctx, target) })
	}
	return func(c ui.C) {
		if !started {
			started = true
			startRead("")
		}
		active := job.done != nil
		job.poll()
		if active && job.done == nil {
			loaded = job.status == "已完成"
			if loaded {
				doc = job.value
				value = ""
				notice = ""
				if saving {
					notice = "文件已保存并回读；不代表配置已生效。"
					if doc.target == "" {
						notice += "如 WSL 2 正在运行，须完全停止后再启动以加载全局配置。"
					} else {
						notice += "目标实例完全停止并重新启动后才会加载配置。"
					}
					if doc.backup != "" {
						notice += " 原文件备份：" + doc.backup
					}
				}
			}
		}
		preview.poll()
		stop.poll()
		busy := job.done != nil || preview.done != nil || stop.done != nil || len(preview.value) != 0
		managementSection(c, "WSL 配置与资源", func() {
			ui.Wrap(c, "仅修改所选字段。已有文件先备份，不执行配置里的命令，也不自动关闭或重启 WSL。").Muted().FontSize(12)
			wasGuest := guest
			ui.Choice(c.Key("config-mode"), &guest, []bool{false, true}, func(g bool) string {
				if g {
					return "发行版 wsl.conf"
				}
				return "全局 .wslconfig"
			}).MaxWidth(360).Disabled(confirm || busy)
			if guest != wasGuest {
				loaded, confirm, idx, notice, value = false, false, 0, "", ""
				if !guest {
					startRead("")
				}
			}
			if guest {
				wslField(c.Key("distro"), "可信发行版名称（读取可能启动它）", &name, "Ubuntu", 0)
				if loaded && name != doc.target {
					loaded = false
				}
			}
			ui.Row(c.Key("read-row")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				if job.status != "" && job.status != "已完成" && job.status != "正在执行…" && job.done == nil {
					wslStatusBadge(c, job.status)
				}
				ui.Spacer(c).Grow(1)
				if gx.Button(c.Key("read"), "读取配置", gx.ButtonToolbar).Outline().Disabled((guest && !wcfgName.MatchString(name)) || confirm || busy).Clicked() {
					target := ""
					if guest {
						target = name
					}
					startRead(target)
				}
			})
			if strings.HasPrefix(job.status, "失败") {
				ui.Wrap(c, job.status).Color(c.Theme().Danger)
			} else if job.done != nil && job.status != "" {
				ui.Wrap(c, job.status).Muted()
			}
			if loaded {
				path := "%USERPROFILE%\\.wslconfig"
				if guest {
					path = doc.target + " · /etc/wsl.conf"
				}
				ui.Row(c.Key("file-row")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, path).FontSize(12).Muted().Mono().Grow(1).Ellipsis()
					if doc.exists {
						gx.Badge(c, "文件存在", gx.BadgeNeutral)
					} else {
						gx.Badge(c, "文件不存在，确认后新建", gx.BadgeWarning)
					}
				})
				fields := doc.fields()
				f := fields[idx]
				old, _, err := wcfgUpdate(doc, f, "")
				if err != nil {
					wslCallout(c.Key("cfg-err"), wslToneDanger, func(c ui.C) {
						ui.Wrap(c, "当前配置无法编辑："+err.Error())
					})
				} else {
					ui.Column(c.Key("fields")).FillWidth().Gap(6).Children(func() {
						for i, field := range fields {
							fk := c.Key("field:" + field.key)
							curText := ""
							if cur, _, curErr := wcfgUpdate(doc, field, ""); curErr != nil {
								curText = "无法读取"
							} else if strings.TrimSpace(cur) == "" {
								curText = "未设置"
							} else {
								curText = cur
							}
							selected := i == idx
							box := ui.Column(fk).FillWidth().Gap(4).Pad(8).Radius(6).Background(c.Theme().Muted)
							if selected {
								box = box.Background(c.Theme().Primary.WithAlpha(0.08).Over(c.Theme().Card)).
									Border(1, c.Theme().Primary.WithAlpha(0.4).Over(c.Theme().Card))
							}
							box.Children(func() {
								ui.Row(fk.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
									ui.Text(fk, field.label).Bold().Grow(1).Shrink(1).Ellipsis()
									ui.Text(fk, curText).FontSize(12).Mono().Muted().Shrink(0)
								})
								ui.Row(fk.Key("meta")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
									ui.Text(fk, "["+field.section+"] "+field.key).FontSize(12).Muted().Mono().Grow(1)
									if selected {
										gx.Badge(fk, "正在编辑", gx.BadgeAccent)
									} else if !confirm && !busy {
										if gx.Button(fk.Key("pick"), "编辑", gx.ButtonInline).Outline().Clicked() {
											idx = i
											value = ""
											notice = ""
										}
									}
								})
							})
						}
					})
					ui.Divider(c).FillWidth()
					ui.Text(c, "编辑 ["+f.section+"] "+f.key).Bold()
					if !confirm && !busy {
						wslField(c.Key("cfg-value"), f.label, &value, "输入新值", 0)
						if gx.Button(c.Key("preview"), "预览更改", gx.ButtonToolbar).Disabled(value == "" || old == value).Clicked() {
							if _, _, err := wcfgUpdate(doc, f, value); err != nil {
								notice = err.Error()
							} else {
								confirm = true
								notice = ""
							}
						}
					} else if confirm {
						wslCallout(c.Key("cfg-confirm"), wslToneWarning, func(c ui.C) {
							ui.Wrap(c, "将 "+f.key+" 从 "+old+" 改为 "+value+"。更改可能影响下次启动或网络连接。")
							ui.Flow(c.Key("actions")).Gap(6).Children(func() {
								if gx.Button(c.Key("save"), "确认写入", gx.ButtonToolbar).Clicked() {
									snapshot, v := doc, value
									confirm = false
									saving = true
									job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (wcfgDoc, error) { return wcfgSave(ctx, snapshot, f, v) })
								}
								if gx.Button(c.Key("cancel"), "取消", gx.ButtonToolbar).Outline().Clicked() {
									confirm = false
								}
							})
						})
					}
				}
				if notice != "" {
					if strings.HasPrefix(notice, "文件已保存") {
						wslCallout(c.Key("notice-ok"), wslToneAccent, func(c ui.C) {
							ui.Wrap(c, notice).FontSize(12)
						})
					} else {
						ui.Wrap(c, notice).FontSize(12).Color(c.Theme().WarningColor())
					}
				}
			}
		})
		managementSection(c, "关闭全部 WSL", func() {
			ui.Wrap(c, "独立操作，不写配置。关闭会中断所有运行实例、终端和后台任务；请先保存工作。").Muted().FontSize(12)
			ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "影响范围先预览，确认前不会执行关闭。").FontSize(12).Muted().Grow(1)
				if gx.Button(c.Key("shutdown-preview"), "列出运行实例", gx.ButtonToolbar).Outline().Disabled(confirm || busy || job.done != nil).Clicked() {
					stop.status = ""
					preview.start(inv.Invalidate, time.Minute, func(ctx context.Context) ([]string, error) {
						return wcfgRunning(ctx, lifecycleRun, lifecycleLocations)
					})
				}
			})
			if preview.status != "" && preview.status != "已完成" {
				wslResultBox(c.Key("preview-state"), preview.status, "")
			}
			if preview.status == "已完成" {
				names := preview.value
				if len(names) == 0 {
					ui.Wrap(c, "当前用户没有运行实例；未执行关闭。").Muted()
				} else {
					wslCallout(c.Key("shutdown-confirm-box"), wslToneWarning, func(c ui.C) {
						ui.Row(c.Key("names")).FillWidth().Items(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "将中断以下运行实例：").Bold()
							for _, n := range names {
								gx.Badge(c, n, gx.BadgeWarning)
							}
						})
						ui.Flow(c.Key("actions")).Gap(6).Children(func() {
							if gx.Button(c.Key("shutdown-confirm"), "确认关闭全部 WSL", gx.ButtonToolbar).DestructiveOutline().Clicked() {
								preview.value, preview.status = nil, ""
								stop.start(inv.Invalidate, time.Minute, func(ctx context.Context) (string, error) {
									return wcfgShutdown(ctx, names, lifecycleRun, lifecycleLocations)
								})
							}
							if gx.Button(c.Key("shutdown-cancel"), "取消关闭", gx.ButtonToolbar).Outline().Clicked() {
								preview.value, preview.status = nil, ""
							}
						})
					})
				}
			}
			if stop.status != "" || stop.value != "" {
				wslResultBox(c.Key("stop-result"), stop.status, stop.value)
			}
		})
	}
}
