package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"guixu/internal/environment/standalone"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/platform/windows/procexec"
)

var npmVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:[-+][0-9A-Za-z.+-]+)?$`)

const npmRegistry = "https://registry.npmjs.org/"

type npmRuntime struct{ node, script, prefix string }

type npmPlan struct {
	id, pkg, current, target string
	action                   standalone.Action
	runtime                  npmRuntime
}

type npmCLI interface {
	preview(context.Context, string, standalone.Action, string) (npmPlan, error)
	apply(context.Context, npmPlan) error
}

type npmManager struct {
	resolve func(context.Context) (npmRuntime, error)
	run     func(context.Context, npmRuntime, ...string) (string, error)
}

func newNPMManager() npmManager { return npmManager{detectNPMRuntime, runNPM} }

// Execute npm-cli.js with Node, rather than evaluating a .cmd shim in a shell.
func detectNPMRuntime(ctx context.Context) (npmRuntime, error) {
	shim, err := exec.LookPath("npm.cmd")
	if err != nil || !filepath.IsAbs(shim) {
		return npmRuntime{}, errors.New("找不到可用的 npm；请先安装 Node.js 和 npm")
	}
	dir := filepath.Dir(shim)
	rt := npmRuntime{node: filepath.Join(dir, "node.exe"), script: filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")}
	if st, err := os.Stat(rt.node); err != nil || !st.Mode().IsRegular() {
		rt.node, err = exec.LookPath("node.exe")
		if err != nil || !filepath.IsAbs(rt.node) {
			return npmRuntime{}, errors.New("找不到 npm 所需的 node.exe")
		}
	}
	if version := cliNPMVersion(dir, "npm"); version == "" {
		return npmRuntime{}, fmt.Errorf("无法确认此 npm 启动器的布局：%s；请使用原管理器", shim)
	}
	if st, err := os.Stat(rt.script); err != nil || !st.Mode().IsRegular() {
		return npmRuntime{}, fmt.Errorf("找不到 npm 官方命令入口：%s", rt.script)
	}
	prefix, err := runNPM(ctx, rt, "prefix", "--global")
	if err != nil {
		return npmRuntime{}, err
	}
	if !filepath.IsAbs(prefix) || strings.ContainsAny(prefix, "\r\n\x00") || filepath.Dir(filepath.Clean(prefix)) == filepath.Clean(prefix) {
		return npmRuntime{}, errors.New("npm 没有返回可用的全局目录")
	}
	rt.prefix = filepath.Clean(prefix)
	return rt, nil
}

func runNPM(ctx context.Context, rt npmRuntime, args ...string) (string, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	argv := append([]string{rt.script}, args...)
	out, err := procexec.HiddenCLIOutput(ctx, rt.node, dir, nil, argv...)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("npm %s 未完成：%w（请查看 npm 自己的诊断日志）", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func npmInstalled(rt npmRuntime, id, pkg string) (string, error) {
	// npm owns the selected prefix, but an unexpected link or broken package is not consent to overwrite it.
	base := filepath.Join(rt.prefix, "node_modules")
	packageDir := filepath.Join(base, filepath.FromSlash(pkg))
	for _, path := range []string{rt.prefix, base, filepath.Dir(packageDir), packageDir, filepath.Join(packageDir, "package.json")} {
		st, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !pathinfo.Plain(st) {
			return "", fmt.Errorf("npm 目录包含链接或重解析点，未执行：%s", path)
		}
	}
	version := cliNPMVersion(rt.prefix, pkg)
	if version != "" {
		if !cliNpmShim(filepath.Join(rt.prefix, id+".cmd"), pkg) {
			return "", fmt.Errorf("不能确认 %s 的 npm 命令入口归属", pkg)
		}
		for _, ext := range []string{"", ".cmd", ".ps1"} {
			shim := filepath.Join(rt.prefix, id+ext)
			st, err := os.Lstat(shim)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || !st.Mode().IsRegular() || !pathinfo.Plain(st) || !npmShimPointsTo(shim, pkg) {
				return "", fmt.Errorf("不能确认 npm 命令入口归属：%s", shim)
			}
		}
		return version, nil
	}
	for _, path := range []string{packageDir, filepath.Join(rt.prefix, id), filepath.Join(rt.prefix, id+".cmd"), filepath.Join(rt.prefix, id+".ps1"), filepath.Join(rt.prefix, id+".exe"), filepath.Join(rt.prefix, id+".bat"), filepath.Join(rt.prefix, id+".com")} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("已有未确认归属的文件，npm 不会覆盖：%s", path)
		}
	}
	return "", nil
}

func (m npmManager) preview(ctx context.Context, id string, action standalone.Action, chosen string) (npmPlan, error) {
	pkg := cliNPMPackage(id)
	if pkg == "" {
		return npmPlan{}, errors.New("不支持此 npm 工具")
	}
	rt, err := m.resolve(ctx)
	if err != nil {
		return npmPlan{}, err
	}
	if chosen != "" && !cliSamePath(chosen, filepath.Join(rt.prefix, id+".cmd")) {
		return npmPlan{}, fmt.Errorf("此副本不属于当前 npm 的全局目录 %s；请先切换到安装它的 Node/npm 环境", rt.prefix)
	}
	current, err := npmInstalled(rt, id, pkg)
	if err != nil {
		return npmPlan{}, err
	}
	p := npmPlan{id: id, pkg: pkg, current: current, action: action, runtime: rt}
	if action == standalone.Uninstall && current != "" {
		return p, nil
	}
	if (action == standalone.Install && current != "") || (action == standalone.Upgrade && current == "") {
		return p, errors.New("当前 npm 的安装状态已变化；请重新检测后选择安装或升级")
	}
	if action != standalone.Install && action != standalone.Upgrade {
		return p, errors.New("当前 npm 中没有可卸载的安装")
	}
	p.target, err = m.run(ctx, rt, "view", pkg+"@latest", "version", "--registry="+npmRegistry, "--"+strings.Split(pkg, "/")[0]+":registry="+npmRegistry)
	if err != nil {
		return p, err
	}
	if !npmVersion.MatchString(p.target) {
		return p, errors.New("npm 官方源未返回明确的版本号")
	}
	if current != "" && !npmNewer(p.target, current) {
		return p, fmt.Errorf("npm 最新版 %s 不高于当前的 %s；未执行升级", p.target, current)
	}
	return p, nil
}

func npmNewer(target, current string) bool {
	// A major/minor/patch comparison never silently replaces a stable release with a prerelease.
	t, _, _ := strings.Cut(target, "+")
	c, _, _ := strings.Cut(current, "+")
	t, preT, _ := strings.Cut(t, "-")
	c, preC, _ := strings.Cut(c, "-")
	if preT != "" {
		return false
	}
	for i, n := range strings.Split(t, ".") {
		other := strings.Split(c, ".")[i]
		if len(n) != len(other) {
			return len(n) > len(other)
		}
		if n != other {
			return n > other
		}
	}
	return preC != ""
}

func (m npmManager) apply(ctx context.Context, p npmPlan) error {
	if cliNPMPackage(p.id) != p.pkg || p.pkg == "" {
		return errors.New("npm 确认目标无效")
	}
	check, stop := context.WithTimeout(ctx, 15*time.Second)
	rt, err := m.resolve(check)
	stop()
	if err != nil {
		return err
	}
	if rt != p.runtime {
		return errors.New("确认后 npm 路径或全局目录已变，请重新确认")
	}
	current, err := npmInstalled(rt, p.id, p.pkg)
	if err != nil {
		return err
	}
	if current != p.current {
		return errors.New("确认后 npm 安装版本已变，请重新确认")
	}
	args := []string{"install", p.pkg + "@" + p.target}
	want := p.target
	switch p.action {
	case standalone.Uninstall:
		if current == "" {
			return errors.New("没有可卸载的 npm 安装")
		}
		args, want = []string{"uninstall", p.pkg, "--ignore-scripts"}, ""
	case standalone.Install, standalone.Upgrade:
		if !npmVersion.MatchString(p.target) || ((current == "") != (p.action == standalone.Install)) || (current != "" && !npmNewer(p.target, current)) {
			return errors.New("npm 安装或升级目标无效")
		}
		for _, ext := range []string{".exe", ".bat", ".com"} {
			path := filepath.Join(rt.prefix, p.id+ext)
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				if err != nil {
					return err
				}
				return fmt.Errorf("npm 目录内存在其他命令入口，未执行：%s", path)
			}
		}
	default:
		return errors.New("不支持此 npm 操作")
	}
	args = append(args, "--global", "--prefix="+rt.prefix, "--no-audit", "--no-fund", "--registry="+npmRegistry, "--"+strings.Split(p.pkg, "/")[0]+":registry="+npmRegistry)
	if _, err := m.run(ctx, rt, args...); err != nil {
		return err
	}
	if p.action == standalone.Uninstall {
		for _, path := range []string{
			filepath.Join(rt.prefix, "node_modules", filepath.FromSlash(p.pkg)),
			filepath.Join(rt.prefix, p.id+".cmd"),
			filepath.Join(rt.prefix, p.id+".ps1"),
			filepath.Join(rt.prefix, p.id),
		} {
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				if err != nil {
					return err
				}
				return fmt.Errorf("npm 已退出，但卸载目标仍存在：%s", path)
			}
		}
		return nil
	}
	got, err := npmInstalled(rt, p.id, p.pkg)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("npm 已退出，但未确认预期安装状态（回读版本 %q）", got)
	}
	return nil
}
