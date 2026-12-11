package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
	"guixu/internal/platform/windows/fileinfo"
	"guixu/internal/platform/windows/sysdir"
)

const lifecycleLxss = `Software\Microsoft\Windows\CurrentVersion\Lxss`

func lifecycleLocations() (map[string]string, error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, lifecycleLxss, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	keys, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	m := make(map[string]string)
	for _, sub := range keys {
		k, err := registry.OpenKey(root, sub, registry.QUERY_VALUE)
		if err != nil {
			return nil, err
		}
		name, _, ne := k.GetStringValue("DistributionName")
		base, _, be := k.GetStringValue("BasePath")
		k.Close()
		if errors.Is(ne, registry.ErrNotExist) {
			continue
		}
		if ne != nil {
			return nil, ne
		}
		if be != nil {
			return nil, be
		}
		m[name] = base
	}
	return m, nil
}

func lifecycleDecode(b []byte) string {
	if len(b)%2 == 0 && (bytes.IndexByte(b, 0) >= 0 || bytes.HasPrefix(b, []byte{0xff, 0xfe})) {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return strings.TrimSpace(strings.TrimPrefix(string(utf16.Decode(u)), "\ufeff"))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
}

func lifecycleRun(ctx context.Context, exe string, args ...string) (string, error) {
	dir, err := sysdir.System()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, exe), args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	out := lifecycleDecode(stdout.Bytes())
	if err != nil {
		return "", fmt.Errorf("%w：%s", err, strings.TrimSpace(out+" "+lifecycleDecode(stderr.Bytes())))
	}
	return out, nil
}

func lifecycleLocationReport(_ context.Context) (string, error) {
	loc, err := lifecycleLocations()
	if err != nil {
		return "", err
	}
	if len(loc) == 0 {
		return "没有已登记的发行版", nil
	}
	var b strings.Builder
	names := make([]string, 0, len(loc))
	for name := range loc {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(&b, "%s · %s\n", name, loc[name])
	}
	return strings.TrimSpace(b.String()), nil
}

var lifecycleOnlineRow = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._+-]*)\s{2,}\S`)

func lifecycleOnline(ctx context.Context) ([]string, error) {
	out, err := lifecycleRun(ctx, "wsl.exe", "--list", "--online")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		m := lifecycleOnlineRow.FindStringSubmatch(line)
		if m != nil && m[1] != "NAME" && !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	if len(names) == 0 {
		return nil, errors.New("官方清单没有可识别的发行版")
	}
	return names, nil
}

func lifecycleTarget(base, id string) (string, error) {
	if base == "" {
		return "", nil
	}
	base = filepath.FromSlash(base)
	vol := filepath.VolumeName(base)
	if !filepath.IsAbs(base) || len(vol) != 2 || vol[1] != ':' {
		return "", errors.New("安装基目录必须是本地盘符绝对路径")
	}
	for _, part := range strings.Split(strings.TrimLeft(base[2:], `\`), `\`) {
		if strings.IndexFunc(part, func(r rune) bool { return r < 32 }) >= 0 {
			return "", errors.New("安装基目录含控制字符")
		}
		if part != "" && (!filepath.IsLocal(part) || part == "." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, `<>:"|?*`)) {
			return "", errors.New("安装基目录含不安全的路径段")
		}
	}
	root := vol + `\`
	fixed, err := fileinfo.IsFixed(root)
	if err != nil || !fixed {
		return "", errors.New("安装位置必须是本机固定磁盘")
	}
	target := filepath.Clean(base)
	if !strings.EqualFold(filepath.Base(target), id) {
		target = filepath.Join(target, id)
	}
	for path := target; !strings.EqualFold(path, root); path = filepath.Dir(path) {
		flags, err := fileinfo.Attributes(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if flags&fileinfo.ReparsePoint != 0 || flags&fileinfo.Directory == 0 {
			return "", errors.New("安装路径不可经过文件或重解析点")
		}
		if id != "" && path == target {
			entries, err := os.ReadDir(path)
			if err != nil {
				return "", err
			}
			if len(entries) > 0 {
				return "", errors.New("安装目标目录非空")
			}
		}
	}
	return target, nil
}

type lifecycleAction struct{ kind, id, base string }

func (a lifecycleAction) execute(ctx context.Context) (string, error) {
	var args []string
	var target string
	switch a.kind {
	case "安装 WSL 本体":
		args = []string{"--install", "--no-distribution"}
	case "更新 WSL":
		args = []string{"--update"}
	case "从 Web 更新":
		args = []string{"--update", "--web-download"}
	case "新发行版默认使用 WSL 2":
		args = []string{"--set-default-version", "2"}
	case "安装发行版":
		names, err := lifecycleOnline(ctx)
		if err != nil {
			return "", err
		}
		if !slices.Contains(names, a.id) || !filepath.IsLocal(a.id) {
			return "", errors.New("不在当前官方清单内")
		}
		loc, err := lifecycleLocations()
		if err != nil {
			return "", err
		}
		for name := range loc {
			if strings.EqualFold(name, a.id) {
				return "", errors.New("已安装同名发行版，未执行安装或迁移")
			}
		}
		target, err = lifecycleTarget(a.base, a.id)
		if err != nil {
			return "", err
		}
		args = []string{"--install", "--distribution", a.id, "--no-launch"}
		if target != "" {
			args = append(args, "--location", target)
		}
	default:
		return "", errors.New("未知操作")
	}
	help, err := lifecycleRun(ctx, "wsl.exe", "--help")
	if err != nil {
		return "", err
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "--") && !slices.Contains(strings.FieldsFunc(help, func(r rune) bool { return !(r == '-' || r >= 'a' && r <= 'z') }), arg) {
			return "", fmt.Errorf("当前 WSL 不支持 %s；未执行操作", arg)
		}
	}
	out, err := lifecycleRun(ctx, "wsl.exe", args...)
	if err != nil {
		return "", err
	}
	if a.id != "" {
		loc, err := lifecycleLocations()
		if err != nil {
			return "", fmt.Errorf("命令已退出，无法复核发行版位置：%w", err)
		}
		base := ""
		for name, dir := range loc {
			if strings.EqualFold(name, a.id) {
				base = dir
				break
			}
		}
		if base == "" {
			return "", errors.New("命令已退出，但未发现发行版登记；请刷新状态")
		}
		if target != "" && !strings.EqualFold(filepath.Clean(strings.TrimPrefix(base, `\\?\`)), target) {
			return "", fmt.Errorf("已登记，但实际位置 %s 与目标不符；不要重复安装", base)
		}
		return "已登记：" + a.id + " · " + base, nil
	}
	return "命令已退出，请刷新状态核实。\n" + out, nil
}

func lifecycleReleases(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/microsoft/WSL/releases?per_page=12", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub：%s", resp.Status)
	}
	var rows []struct {
		Tag     string `json:"tag_name"`
		Preview bool   `json:"prerelease"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rows); err != nil {
		return "", err
	}
	var list []string
	for _, r := range rows {
		kind := "正式版"
		if r.Preview {
			kind = "预览版"
		}
		list = append(list, r.Tag+" · "+kind)
	}
	if len(list) == 0 {
		return "", errors.New("官方发布清单为空")
	}
	return strings.Join(list, "\n"), nil
}
