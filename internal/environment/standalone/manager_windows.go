package standalone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/filelock"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
	"guixu/internal/unpack"
)

type Tool struct {
	ID, Name, Exe string
	Source        string
	required      []string
}

var tools = [...]Tool{
	{ID: "claude", Name: "Claude Code", Exe: "claude.exe", Source: "Anthropic · Windows 原生版"},
	{ID: "codex", Name: "Codex CLI", Exe: "bin/codex.exe", Source: "OpenAI · Windows 独立版", required: []string{
		"codex-package.json", "bin/codex-code-mode-host.exe", "codex-path/rg.exe",
		"codex-resources/codex-command-runner.exe", "codex-resources/codex-windows-sandbox-setup.exe",
	}},
	{ID: "omp", Name: "Oh My Pi", Exe: "omp.exe", Source: "Stencil Labs · Windows 签名二进制"},
}

func Lookup(id string) (Tool, bool) {
	for _, tool := range tools {
		if tool.ID == id {
			return tool, true
		}
	}
	return Tool{}, false
}

type Release struct {
	Version string
	Asset   artifact.Asset
}

type Action string

const (
	Install   Action = "安装"
	Upgrade   Action = "升级"
	Uninstall Action = "卸载"
)

var numericVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

const receiptName = ".guixu-standalone.json"

type receipt struct {
	ID      string   `json:"id"`
	Version string   `json:"version"`
	Digest  string   `json:"artifactSha256"`
	Files   []string `json:"files"`
}

type Installed struct {
	Path    string
	Version string
}

type Plan struct {
	Tool     Tool
	Action   Action
	Current  Installed
	Target   Release
	Dir      string
	recovery string
	digest   string
}

type Manager struct {
	root    string
	http    *http.Client
	resolve func(context.Context, *http.Client, Tool, string) (Release, error)
	check   func(context.Context, Tool, string, string) error
	idle    func(string, []string) error
}

func New(root string) *Manager {
	return &Manager{root: root, http: &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "https" || r.URL.User != nil {
			return errors.New("发布服务器重定向不安全或次数过多")
		}
		return nil
	}}, resolve: resolveRelease, check: checkBinary, idle: idleTree}
}

func (m *Manager) dir(id string) (string, error) {
	if _, ok := Lookup(id); !ok {
		return "", fmt.Errorf("不支持独立版工具 %q", id)
	}
	root, err := filepath.Abs(m.root)
	if err != nil || m.root == "" {
		return "", errors.New("归墟数据目录无效")
	}
	return filepath.Join(dataroot.FeatureDataDirIn(root, spec.FeatureEnvCheck), "standalone", id), nil
}

// Inspect reports Guixu's installation only; PATH entries are not ownership evidence.
func (m *Manager) Inspect(id string) (Installed, error) {
	tool, _ := Lookup(id)
	dir, err := m.dir(id)
	if err != nil {
		return Installed{}, err
	}
	current, _, _, err := readState(dir, tool)
	return current, err
}

func (m *Manager) Preview(ctx context.Context, id string, action Action) (Plan, error) {
	dir, err := m.dir(id)
	if err != nil {
		return Plan{}, err
	}
	tool, _ := Lookup(id)
	current, rec, recovery, err := readState(dir, tool)
	p := Plan{Tool: tool, Action: action, Current: current, Dir: dir, recovery: recovery, digest: rec.Digest}
	if err != nil {
		return p, err
	}
	switch action {
	case Uninstall:
		if current.Version == "" {
			return p, errors.New("没有归墟安装的独立版")
		}
		return p, nil
	case Install, Upgrade:
		if (current.Version == "") != (action == Install) {
			return p, errors.New("安装状态已变，请重新检测")
		}
	default:
		return p, errors.New("不支持此操作")
	}
	p.Target, err = m.resolve(ctx, m.http, tool, runtime.GOARCH)
	if err == nil && current.Version != "" && compareVersions(p.Target.Version, current.Version) <= 0 {
		err = fmt.Errorf("官方版本 %s 不高于已安装的 %s；不降级或覆盖同版本", p.Target.Version, current.Version)
	}
	return p, err
}

func compareVersions(a, b string) int {
	var x, y [3]int
	_, _ = fmt.Sscanf(a, "%d.%d.%d", &x[0], &x[1], &x[2])
	_, _ = fmt.Sscanf(b, "%d.%d.%d", &y[0], &y[1], &y[2])
	return slices.Compare(x[:], y[:])
}

func (m *Manager) Apply(ctx context.Context, p Plan, report func(int64, int64)) (err error) {
	tool, ok := Lookup(p.Tool.ID)
	dir, derr := m.dir(p.Tool.ID)
	if !ok || derr != nil || dir != p.Dir {
		return errors.New("确认的安装目标已失效")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ensureDirs(filepath.Dir(dir)); err != nil {
		return err
	}
	lock, err := filelock.Acquire(filepath.Join(filepath.Dir(dir), tool.ID+".lock"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Release()) }()

	current, rec, backup, err := readState(dir, tool)
	if err != nil {
		return err
	}
	if current != p.Current || backup != p.recovery || rec.Digest != p.digest {
		return errors.New("确认后的安装状态已变化，请重新查看")
	}
	if backup != "" && current.Path != filepath.Join(dir, tool.Exe) {
		if err := pathinfo.MoveNew(backup, dir); err != nil {
			return fmt.Errorf("恢复上次升级前的版本失败：%w", err)
		}
		backup = ""
	}
	if backup != "" {
		if err := m.remove(backup, tool); err != nil {
			return fmt.Errorf("清理上次升级保留的旧版失败：%w", err)
		}
	}
	if p.Action == Uninstall {
		if rec.Version == "" {
			return errors.New("没有可卸载的独立版")
		}
		if err := m.checkRemoval(dir, rec); err != nil {
			return err
		}
		retired := dir + ".previous"
		if err := pathinfo.MoveNew(dir, retired); err != nil {
			return fmt.Errorf("无法让出安装目录；请关闭该独立版的终端后重试：%w", err)
		}
		if err := m.checkRemoval(retired, rec); err != nil {
			return errors.Join(err, pathinfo.MoveNew(retired, dir))
		}
		return m.remove(retired, tool)
	}
	if (p.Action != Install && p.Action != Upgrade) || !numericVersion.MatchString(p.Target.Version) ||
		(p.Action == Install) != (rec.Version == "") || (rec.Version != "" && compareVersions(p.Target.Version, rec.Version) <= 0) {
		return errors.New("安装或升级计划无效")
	}
	stage, finish, err := dataroot.BeginStaging(dir)
	if err != nil {
		return err
	}
	defer finish(&err)
	image := stage
	asset := p.Target.Asset
	download := filepath.Join(stage, tool.Exe)
	archive := tool.ID == "codex"
	if archive {
		download = filepath.Join(stage, "payload.tar.gz")
	}
	want, err := artifact.ParseDigest(asset.Digest)
	if err != nil || asset.Size <= 0 || asset.Size > maxReleaseBytes {
		return errors.New("发布文件没有有效的官方摘要或大小")
	}
	if _, err := (&artifact.Client{HTTPClient: m.http, FetchTimeout: 15 * time.Minute}).FetchContext(ctx, asset, want, download, report); err != nil {
		return err
	}
	if archive {
		image = filepath.Join(stage, "image")
		if _, err := unpack.TarGz(ctx, download, image, unpack.DefaultLimits); err != nil {
			return fmt.Errorf("解包 Codex：%w", err)
		}
		if err := os.Remove(download); err != nil {
			return err
		}
	}
	files, err := inventory(image)
	if err != nil {
		return err
	}
	for _, name := range append(slices.Clone(tool.required), tool.Exe) {
		if !slices.Contains(files, filepath.FromSlash(name)) {
			return fmt.Errorf("下载的独立版缺少 %s", name)
		}
	}
	if err := m.check(ctx, tool, image, p.Target.Version); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(receipt{ID: tool.ID, Version: p.Target.Version, Digest: want, Files: files})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(image, receiptName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	defer func() {
		if image != stage {
			if e := os.Remove(stage); e != nil && !errors.Is(e, fs.ErrNotExist) && err == nil {
				err = fmt.Errorf("版本已切换，暂存目录清理失败：%w", e)
			}
		}
	}()
	if rec.Version == "" {
		return pathinfo.MoveNew(image, dir)
	}
	if checked, actual, err := readInstalled(dir, tool); err != nil || checked.Version != rec.Version || actual.Digest != rec.Digest {
		return errors.Join(errors.New("安装在下载期间发生变化，未切换版本"), err)
	}
	if err := m.checkRemoval(dir, rec); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	backup = dir + ".previous"
	if err := pathinfo.MoveNew(dir, backup); err != nil {
		return fmt.Errorf("无法让出旧版本；请关闭该独立版的终端后重试：%w", err)
	}
	if err := m.checkRemoval(backup, rec); err != nil {
		return errors.Join(err, pathinfo.MoveNew(backup, dir))
	}
	if err := pathinfo.MoveNew(image, dir); err != nil {
		return errors.Join(err, pathinfo.MoveNew(backup, dir))
	}
	if err := m.remove(backup, tool); err != nil {
		return fmt.Errorf("新版本已生效；旧版本未能清理：%w", err)
	}
	return nil
}

func readState(dir string, tool Tool) (Installed, receipt, string, error) {
	current, rec, err := readInstalled(dir, tool)
	if err != nil {
		return current, rec, "", err
	}
	previous, old, err := readInstalled(dir+".previous", tool)
	if err != nil {
		return current, rec, "", err
	}
	if previous.Version == "" {
		return current, rec, "", nil
	}
	if current.Version == "" {
		return previous, old, dir + ".previous", nil
	}
	return current, rec, dir + ".previous", nil
}

func readInstalled(dir string, tool Tool) (Installed, receipt, error) {
	var rec receipt
	if err := checkDirs(filepath.Dir(dir)); errors.Is(err, fs.ErrNotExist) {
		return Installed{}, rec, nil
	} else if err != nil {
		return Installed{}, rec, err
	}
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Installed{}, rec, nil
	}
	if err != nil {
		return Installed{}, rec, err
	}
	if !st.IsDir() || !pathinfo.Plain(st) {
		return Installed{}, rec, fmt.Errorf("安装目录不是普通目录：%s", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Installed{}, rec, err
	}
	defer root.Close()
	st, err = root.Lstat(receiptName)
	if err != nil || !st.Mode().IsRegular() || !pathinfo.Plain(st) {
		return Installed{}, rec, fmt.Errorf("无法确认归墟拥有安装目录：%s", dir)
	}
	f, err := root.Open(receiptName)
	if err != nil {
		return Installed{}, rec, err
	}
	defer f.Close()
	if st.Size() > 1<<20 {
		return Installed{}, rec, fmt.Errorf("安装凭据过大：%s", dir)
	}
	if err := json.NewDecoder(f).Decode(&rec); err != nil || rec.ID != tool.ID || !numericVersion.MatchString(rec.Version) || !slices.Contains(rec.Files, filepath.FromSlash(tool.Exe)) {
		return Installed{}, rec, fmt.Errorf("安装凭据无效：%s", dir)
	}
	if _, err := artifact.ParseDigest("sha256:" + rec.Digest); err != nil {
		return Installed{}, rec, fmt.Errorf("安装凭据没有有效摘要：%s", dir)
	}
	for _, name := range append(slices.Clone(tool.required), tool.Exe) {
		for sub := filepath.Dir(name); sub != "."; sub = filepath.Dir(sub) {
			st, err := root.Lstat(sub)
			if err != nil || !st.IsDir() || !pathinfo.Plain(st) {
				return Installed{}, rec, fmt.Errorf("安装包含不可用的子目录：%s", filepath.Join(dir, sub))
			}
		}
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || !pathinfo.Plain(st) || st.Size() == 0 {
			return Installed{}, rec, fmt.Errorf("安装缺少可用的程序文件：%s", filepath.Join(dir, name))
		}
	}
	return Installed{Path: filepath.Join(dir, tool.Exe), Version: rec.Version}, rec, nil
}

func checkDirs(dir string) error {
	if parent := filepath.Dir(dir); parent != dir {
		if err := checkDirs(parent); err != nil {
			return err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || !pathinfo.Plain(st) {
		return fmt.Errorf("拒绝非普通目录：%s", dir)
	}
	return nil
}

func ensureDirs(dir string) error {
	if err := checkDirs(dir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := ensureDirs(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return checkDirs(dir)
}

func inventory(dir string) ([]string, error) {
	var paths []string
	err := filepath.Walk(dir, func(path string, st fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !pathinfo.Plain(st) {
			return fmt.Errorf("安装里含重解析点：%s", path)
		}
		if st.IsDir() {
			return nil
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("不是普通文件：%s", path)
		}
		rel, err := filepath.Rel(dir, path)
		if err == nil {
			paths = append(paths, rel)
		}
		return err
	})
	return paths, err
}

func (m *Manager) remove(dir string, tool Tool) error {
	_, rec, err := readInstalled(dir, tool)
	if err != nil {
		return err
	}
	if err := m.checkRemoval(dir, rec); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(dir)
	return root.RemoveAll(name)
}

func (m *Manager) checkRemoval(dir string, rec receipt) error {
	files, err := inventory(dir)
	if err != nil {
		return err
	}
	for _, path := range files {
		if path != receiptName && !slices.Contains(rec.Files, path) {
			return fmt.Errorf("目录中有归墟未安装的文件，拒绝删除：%s", filepath.Join(dir, path))
		}
	}
	return m.idle(dir, files)
}

func idleTree(dir string, paths []string) error {
	scan, err := procinfo.Open()
	if err != nil {
		return err
	}
	for _, name := range paths {
		if !strings.EqualFold(filepath.Ext(name), ".exe") {
			continue
		}
		ps, err := scan.ByName(filepath.Base(name))
		if err != nil {
			return err
		}
		for _, proc := range ps {
			if strings.EqualFold(proc.Path, filepath.Join(dir, name)) || (proc.Path == "" && !errors.Is(proc.DetailErr, procinfo.ErrNotFound)) {
				return fmt.Errorf("%s 正在使用或无法确认已退出（PID %d）；请关闭会话后重试", filepath.Base(name), proc.PID)
			}
		}
	}
	return nil
}
