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
	return func(c ui.C) {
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
			ui.Wrap(c, "仅修改所选字段。已有文件先备份，不执行配置里的命令，也不自动关闭或重启 WSL。")
			if !confirm && !busy {
				if ui.Button(c.Key("config-mode"), map[bool]string{true: "切换到全局资源配置", false: "切换到发行版配置"}[guest]).Outline().Clicked() {
					guest = !guest
					loaded = false
					idx = 0
					notice = ""
					value = ""
				}
				if guest {
					ui.TextField(c.Key("distro"), &name, "可信发行版名称（读取可能启动它）", "Ubuntu")
					if loaded && name != doc.target {
						loaded = false
					}
				}
				if ui.Button(c.Key("read"), "读取配置").Disabled(guest && !wcfgName.MatchString(name)).Clicked() {
					target := ""
					if guest {
						target = name
					}
					loaded = false
					notice = ""
					saving = false
					job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (wcfgDoc, error) { return wcfgRead(ctx, target) })
				}
			}
			if loaded {
				path := "%USERPROFILE%\\.wslconfig"
				if guest {
					path = doc.target + " · /etc/wsl.conf"
				}
				ui.Wrap(c, path)
				if !doc.exists {
					ui.Wrap(c, "文件不存在，确认后新建。")
				}
				fields := doc.fields()
				if !confirm && !busy {
					for i, f := range fields {
						if ui.Button(c.Key(f.key), f.label).Outline().Disabled(i == idx).Clicked() {
							idx = i
							value = ""
							notice = ""
						}
					}
				}
				f := fields[idx]
				old, _, err := wcfgUpdate(doc, f, "")
				if err != nil {
					ui.Wrap(c, err.Error())
					return
				}
				ui.Wrap(c, "["+f.section+"] "+f.key+" · 当前值："+old)
				if !confirm && !busy {
					ui.TextField(c.Key("cfg-value"), &value, f.label, "输入新值")
					if ui.Button(c.Key("preview"), "预览更改").Disabled(value == "" || old == value).Clicked() {
						_, _, err := wcfgUpdate(doc, f, value)
						if err != nil {
							notice = err.Error()
						} else {
							confirm = true
							notice = ""
						}
					}
				} else if confirm {
					ui.Wrap(c, "将 "+f.key+" 改为 "+value+"。更改可能影响下次启动或网络连接。")
					if ui.Button(c.Key("save"), "确认写入").Clicked() {
						snapshot, v := doc, value
						confirm = false
						saving = true
						job.start(inv.Invalidate, time.Minute, func(ctx context.Context) (wcfgDoc, error) { return wcfgSave(ctx, snapshot, f, v) })
					}
					if ui.Button(c.Key("cancel"), "取消").Outline().Clicked() {
						confirm = false
					}
				}
			}
			if job.status != "" {
				ui.Wrap(c, job.status)
			}
			if notice != "" {
				ui.Wrap(c, notice)
			}
		})
		managementSection(c, "关闭全部 WSL", func() {
			ui.Wrap(c, "独立操作，不写配置。关闭会中断所有运行实例、终端和后台任务；请先保存工作。")
			if ui.Button(c.Key("shutdown-preview"), "列出运行实例").Outline().Disabled(confirm || busy || job.done != nil).Clicked() {
				stop.status = ""
				preview.start(inv.Invalidate, time.Minute, func(ctx context.Context) ([]string, error) {
					return wcfgRunning(ctx, lifecycleRun, lifecycleLocations)
				})
			}
			if preview.status == "已完成" {
				names := preview.value
				if len(names) == 0 {
					ui.Wrap(c, "当前用户没有运行实例；未执行关闭。")
				} else {
					ui.Wrap(c, "将中断以下运行实例："+strings.Join(names, "、"))
					if ui.Button(c.Key("shutdown-confirm"), "确认关闭全部 WSL").Clicked() {
						preview.value, preview.status = nil, ""
						stop.start(inv.Invalidate, time.Minute, func(ctx context.Context) (string, error) {
							return wcfgShutdown(ctx, names, lifecycleRun, lifecycleLocations)
						})
					}
					if ui.Button(c.Key("shutdown-cancel"), "取消关闭").Outline().Clicked() {
						preview.value, preview.status = nil, ""
					}
				}
			} else if preview.status != "" {
				ui.Wrap(c, preview.status)
			}
			if stop.status != "" {
				ui.Wrap(c, stop.status+" "+stop.value)
			}
		})
	}
}
