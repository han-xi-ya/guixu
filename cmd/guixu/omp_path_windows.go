package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"guixu/internal/environment/detect"
)

const ompPathReceipt = "OMPPathOverride"

type ompPathStore struct {
	user, system                 registry.Key
	userKey, systemKey, stateKey string
	notify                       func() error
}

func windowsOMPPath() *ompPathStore {
	return &ompPathStore{registry.CURRENT_USER, registry.LOCAL_MACHINE, `Environment`, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, `Software\guixu`, notifyEnvironment}
}

type ompPathReceiptData struct {
	Entry  string
	Absent bool
}

type ompPathValue struct {
	raw  string
	kind uint32 // zero means absent
}

func readPathValue(k registry.Key, name string) (ompPathValue, error) {
	raw, kind, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return ompPathValue{}, nil
	}
	return ompPathValue{raw, kind}, err
}

func (s *ompPathStore) receipt() (ompPathReceiptData, error) {
	var r ompPathReceiptData
	k, err := registry.OpenKey(s.user, s.stateKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer k.Close()
	v, err := readPathValue(k, ompPathReceipt)
	if err != nil || v.kind == 0 {
		return r, err
	}
	if err := json.Unmarshal([]byte(v.raw), &r); err != nil || !filepath.IsAbs(r.Entry) || !strings.HasSuffix(r.Entry, `\.`) || strings.ContainsAny(r.Entry, `;"%`) {
		return ompPathReceiptData{}, errors.New("归墟添加的 omp PATH 条目记录无效，未修改 PATH")
	}
	return r, nil
}

type ompPathPlan struct {
	before  ompPathValue
	after   string
	receipt ompPathReceiptData
	target  string
}

func pathParts(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ";")
}

// Keep quotes and separators verbatim when editing PATH. A semicolon inside a
// quoted directory name is not an entry boundary.
func rawPathParts(raw string) []string {
	if raw == "" {
		return nil
	}
	var parts []string
	start, quoted := 0, false
	for i, c := range raw {
		switch c {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				parts = append(parts, raw[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, raw[start:])
}

func ompPathMatch(path, extensions ompPathValue) (string, error) {
	return scanOMPPath(path, extensions, nil)
}

// When collect is set, keep all matches in PATH order as well as the first hit.
func scanOMPPath(path, extensions ompPathValue, collect func(string)) (first string, err error) {
	raw := path.raw
	if path.kind == registry.EXPAND_SZ {
		raw, err = registry.ExpandString(raw)
		if err != nil {
			return "", err
		}
	}
	for _, dir := range filepath.SplitList(raw) {
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) || (path.kind == registry.EXPAND_SZ && strings.Contains(dir, "%")) {
			return "", fmt.Errorf("无法确认 PATH 项的优先级：%s", dir)
		}
		for _, ext := range pathParts(extensions.raw) {
			if !strings.HasPrefix(ext, ".") || strings.ContainsAny(ext, `\/:*?"<>|`) {
				continue
			}
			candidate := filepath.Join(dir, detect.ToolOmp+ext)
			info, err := os.Stat(candidate)
			if err == nil && info.Mode().IsRegular() {
				if collect == nil {
					return candidate, nil
				}
				if first == "" {
					first = candidate
				}
				collect(candidate)
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return first, err
			}
		}
	}
	return first, nil
}

type ompPathStatus struct {
	path       string
	paths      []string
	system     bool
	owned      bool
	receiptErr error
}

// status resolves the saved PATH, not Guixu's inherited PATH.
func (s *ompPathStore) status() (ompPathStatus, error) {
	r, receiptErr := s.receipt()
	res := ompPathStatus{owned: r.Entry != "", receiptErr: receiptErr}
	k, err := registry.OpenKey(s.user, s.userKey, registry.QUERY_VALUE)
	if err != nil {
		return res, err
	}
	defer k.Close()
	collect := func(path string) { res.paths = append(res.paths, path) }
	hit, extensions, err := s.systemOMP(k, collect)
	if err != nil && hit == "" {
		return res, err
	}
	if hit != "" {
		res.path, res.system = hit, true
	}
	user, err := readPathValue(k, "Path")
	if err != nil {
		return res, err
	}
	userHit, err := scanOMPPath(user, extensions, collect)
	if !res.system {
		res.path = userHit
		return res, err
	}
	// A later user entry cannot change a known system winner.
	return res, nil
}

func (s *ompPathStore) systemOMP(user registry.Key, collect func(string)) (string, ompPathValue, error) {
	machine, err := registry.OpenKey(s.system, s.systemKey, registry.QUERY_VALUE)
	if err != nil {
		return "", ompPathValue{}, err
	}
	defer machine.Close()
	path, err := readPathValue(machine, "Path")
	if err != nil {
		return "", ompPathValue{}, err
	}
	extensions, err := readPathValue(user, "PATHEXT")
	if err != nil {
		return "", ompPathValue{}, err
	}
	if extensions.kind == 0 {
		extensions, err = readPathValue(machine, "PATHEXT")
		if err != nil {
			return "", ompPathValue{}, err
		}
	}
	if extensions.kind == 0 {
		extensions.raw = ".COM;.EXE;.BAT;.CMD"
	} else if extensions.kind == registry.EXPAND_SZ {
		extensions.raw, err = registry.ExpandString(extensions.raw)
		if err != nil {
			return "", ompPathValue{}, err
		}
	}
	hit, err := scanOMPPath(path, extensions, collect)
	return hit, extensions, err
}

func (s *ompPathStore) plan(k registry.Key, target string, undo bool) (ompPathPlan, error) {
	before, err := readPathValue(k, "Path")
	if err != nil {
		return ompPathPlan{}, err
	}
	r, err := s.receipt()
	if err != nil {
		return ompPathPlan{}, err
	}
	p := ompPathPlan{before: before, receipt: r, target: target}
	parts := rawPathParts(before.raw)
	if undo {
		if r.Entry == "" {
			return p, errors.New("没有归墟添加的 omp PATH 条目可移除")
		}
		i := slices.Index(parts, r.Entry)
		if i >= 0 {
			if slices.Contains(parts[i+1:], r.Entry) {
				return p, errors.New("PATH 中有重复的归墟条目，无法安全移除")
			}
			parts = slices.Delete(parts, i, i+1)
		}
		p.after = strings.Join(parts, ";")
		return p, nil
	}
	if r.Entry != "" {
		return p, errors.New("请先移除归墟上次添加的 omp PATH 条目")
	}
	if !filepath.IsAbs(target) || !strings.EqualFold(filepath.Base(target), "omp.exe") || strings.ContainsAny(target, `;"%`) {
		return p, errors.New("独立版路径不能加入 PATH")
	}
	info, err := os.Stat(target)
	if err != nil {
		return p, err
	}
	if !info.Mode().IsRegular() {
		return p, errors.New("找不到归墟管理的 omp.exe")
	}
	hit, extensions, err := s.systemOMP(k, nil)
	if err != nil {
		return p, err
	}
	if !slices.ContainsFunc(pathParts(extensions.raw), func(x string) bool { return strings.EqualFold(x, ".EXE") }) {
		return p, errors.New("PATHEXT 不含 .EXE，无法设置默认 omp")
	}
	if hit != "" && !cliSamePath(hit, target) {
		return p, fmt.Errorf("系统 PATH 中的 omp 优先于用户 PATH，未修改：%s", hit)
	}
	p.receipt = ompPathReceiptData{Entry: filepath.Dir(target) + `\.`, Absent: before.kind == 0}
	if slices.Contains(parts, p.receipt.Entry) {
		return p, errors.New("用户 PATH 已有同样的条目，归墟不会接管")
	}
	hit, err = ompPathMatch(ompPathValue{raw: p.receipt.Entry}, extensions)
	if err != nil {
		return p, err
	}
	if !cliSamePath(hit, target) {
		return p, fmt.Errorf("独立版目录命中了其他 omp 命令：%s", hit)
	}
	p.after = strings.Join(append([]string{p.receipt.Entry}, parts...), ";")
	return p, nil
}

func (s *ompPathStore) preview(target string, undo bool) (ompPathPlan, error) {
	k, err := registry.OpenKey(s.user, s.userKey, registry.QUERY_VALUE)
	if err != nil {
		return ompPathPlan{}, err
	}
	defer k.Close()
	return s.plan(k, target, undo)
}

// apply rechecks the preview against current registry values before writing.
// The second return reports a broadcast failure after a successful write.
func (s *ompPathStore) apply(preview ompPathPlan, undo bool) (error, error) {
	k, err := registry.OpenKey(s.user, s.userKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err, nil
	}
	defer k.Close()
	p, err := s.plan(k, preview.target, undo)
	if err != nil {
		return err, nil
	}
	if p != preview {
		return errors.New("PATH 在确认前已变更，请重新预览"), nil
	}
	state, _, err := registry.CreateKey(s.user, s.stateKey, registry.SET_VALUE)
	if err != nil {
		return err, nil
	}
	defer state.Close()
	if !undo {
		data, err := json.Marshal(p.receipt)
		if err != nil {
			return err, nil
		}
		if err := state.SetStringValue(ompPathReceipt, string(data)); err != nil {
			return err, nil
		}
	}
	if p.before.raw != p.after {
		switch {
		case undo && p.after == "" && p.receipt.Absent:
			err = k.DeleteValue("Path")
		case p.before.kind == registry.EXPAND_SZ:
			err = k.SetExpandStringValue("Path", p.after)
		default:
			err = k.SetStringValue("Path", p.after)
		}
		if err != nil {
			if !undo {
				err = errors.Join(err, state.DeleteValue(ompPathReceipt))
			}
			return err, nil
		}
	}
	if undo {
		if err := state.DeleteValue(ompPathReceipt); err != nil {
			return fmt.Errorf("已处理归墟添加的 PATH 条目，但未能删除对应记录：%w", err), nil
		}
	}
	if p.before.raw != p.after {
		return nil, s.notify()
	}
	return nil, nil
}

var envBroadcast = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

func notifyEnvironment() error {
	name, _ := windows.UTF16PtrFromString("Environment")
	var result uintptr
	ok, _, err := envBroadcast.Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(name)), 0x0002, 150, uintptr(unsafe.Pointer(&result)))
	if ok == 0 {
		return err
	}
	return nil
}
