package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/engine"
	"guixu/internal/platform/windows/quickwheel"
	"guixu/internal/platform/windows/workset"
	"guixu/internal/spec"
	"guixu/internal/systemtool"
	gx "guixu/internal/ui"
)

type wheelEntry struct {
	Label    string
	Path     string       `json:",omitempty"`
	Feature  string       `json:",omitempty"`
	Children []wheelEntry `json:",omitempty"`
}

func (a wheelEntry) key() string {
	switch {
	case a.Path != "":
		return "exe:" + strings.ToLower(filepath.Clean(a.Path))
	case a.Feature != "":
		return "feature:" + a.Feature
	default:
		return "group:" + a.Label
	}
}

// wheelKeys 收集当前配置里所有条目的去重键（顶层与组内共用同一命名空间）。
func wheelKeys(entries []wheelEntry) map[string]bool {
	keys := make(map[string]bool)
	var walk func([]wheelEntry)
	walk = func(list []wheelEntry) {
		for _, a := range list {
			keys[a.key()] = true
			walk(a.Children)
		}
	}
	walk(entries)
	return keys
}

type wheelConfig struct {
	Enabled bool
	Apps    []wheelEntry
}

func (v wheelConfig) validate() error {
	if len(v.Apps) > 8 || (v.Enabled && len(v.Apps) == 0) {
		return errors.New("轮盘最多 8 项，空轮盘不能启用")
	}
	seen := make(map[string]bool)
	var check func(wheelEntry, bool) error
	check = func(a wheelEntry, member bool) error {
		if strings.TrimSpace(a.Label) == "" {
			return errors.New("条目名称不能为空")
		}
		switch {
		case a.Children != nil:
			if member || len(a.Children) == 0 || len(a.Children) > 16 || a.Feature != "" || a.Path != "" {
				return errors.New("分组需要 1 至 16 个成员，不能嵌套")
			}
			for _, child := range a.Children {
				if err := check(child, true); err != nil {
					return err
				}
			}
		case a.Feature != "":
			if strings.TrimSpace(a.Feature) == "" || a.Path != "" {
				return errors.New("无效的归墟应用条目")
			}
		default:
			if !filepath.IsAbs(a.Path) || !strings.EqualFold(filepath.Ext(a.Path), ".exe") {
				return errors.New("请选择完整 EXE 路径")
			}
		}
		key := a.key()
		if seen[key] {
			return errors.New("条目已经在轮盘中：" + a.Label)
		}
		seen[key] = true
		return nil
	}
	for _, a := range v.Apps {
		if err := check(a, false); err != nil {
			return err
		}
	}
	return nil
}
// wheelAppLabel 按轮盘目录的同一口径取条目显示名，默认预设不重复写软件名。
func wheelAppLabel(id string) string {
	if id == spec.WheelWindow {
		return wheelWindowLabel
	}
	for _, f := range featurePages {
		if f.id == id {
			return f.title
		}
	}
	for tool := range systemtool.Catalog() {
		if tool.ShortcutID() == id {
			return tool.Name
		}
	}
	if s, ok := spec.Get(id); ok {
		return s.NameCN
	}
	for _, s := range spec.InstalledElectronApps() {
		if s.ID == id {
			return s.NameCN
		}
	}
	for _, p := range windowsPackages {
		if p.id == id {
			return p.title
		}
	}
	return ""
}

// defaultWheelConfig 是首启预设：四组各占一格，组名同时是轮盘扇区上的短标签。
func defaultWheelConfig() wheelConfig {
	feature := func(id string) wheelEntry {
		return wheelEntry{Label: wheelAppLabel(id), Feature: id}
	}
	shortcut := func(id string) wheelEntry {
		tool, ok := systemtool.Lookup(id)
		if !ok {
			return wheelEntry{}
		}
		return wheelEntry{Label: tool.Name, Feature: tool.ShortcutID()}
	}
	group := func(label string, members ...wheelEntry) wheelEntry {
		out := wheelEntry{Label: label}
		for _, m := range members {
			if m.Label != "" {
				out.Children = append(out.Children, m)
			}
		}
		return out
	}
	win := os.Getenv("SystemRoot")
	builtins := []wheelEntry{
		{Label: "记事本", Path: filepath.Join(win, "System32", "notepad.exe")},
		{Label: "计算器", Path: filepath.Join(win, "System32", "calc.exe")},
		{Label: "文件管理器", Path: filepath.Join(win, "explorer.exe")},
	}
	return wheelConfig{Apps: []wheelEntry{
		group("网络工具",
			feature(spec.FeatureNettest),
			feature(spec.FeatureSpeedtest),
			feature(spec.FeatureLan),
			feature(spec.FeaturePublicIP),
			feature(spec.FeatureWiFi),
			feature(spec.FeaturePortKill),
			feature(spec.FeaturePortscan),
			feature(spec.FeatureFileshare),
		),
		group("系统工具",
			builtins[0],
			builtins[1],
			builtins[2],
			shortcut(systemtool.HostsID),
			shortcut(systemtool.ControlID),
			shortcut(systemtool.CompMgmtID),
			shortcut(systemtool.NetworkID),
			shortcut(systemtool.RegeditID),
			shortcut(systemtool.EnvID),
			shortcut(systemtool.FirewallID),
			feature(spec.WheelWindow),
			feature(spec.AppArke),
			feature(spec.FeatureSysInfo),
			feature(spec.FeatureTaskbarTB),
			feature(spec.AppHEUKMS),
			feature(spec.AppMangoDisk),
		),
		group("开发日常",
			feature(spec.FeatureWechat),
			feature(spec.FeatureJSON),
			feature(spec.FeatureQRCode),
			feature(spec.FeatureTerminal),
			feature(spec.AppBcu),
			feature(spec.AppCCSwitch),
			feature(spec.AppCrossdesk),
			feature(spec.AppFlClash),
			feature(spec.AppDbx),
			feature(spec.AppPaseo),
			feature(spec.AppMotty),
			feature(spec.AppOpenIDEA),
			feature(spec.AppArgus),
			feature(spec.FeatureWSL),
			feature(spec.AppSniplite),
			feature(spec.FeatureEnvCheck),
		),
		group("图片视频",
			feature(spec.AppGuoheView),
			feature(spec.AppBili23),
			feature(spec.AppEscrcpy),
			feature(spec.PkgRecordly),
			feature(spec.PkgDouzy),
			feature(spec.PkgEarTrumpet),
			feature(spec.AppPicLite),
			feature(spec.AppIPhoneMirror),
			feature(spec.AppMarkeron),
			feature(spec.AppZenLink),
			feature(spec.AppKeyviz),
		),
	}}
}

func loadWheel(path string) (wheelConfig, error) {
	var v wheelConfig
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		v = defaultWheelConfig()
	} else if err != nil {
		return v, err
	} else if err = json.Unmarshal(b, &v); err != nil {
		return wheelConfig{}, err
	}
	return v, v.validate()
}
func saveWheel(path string, v wheelConfig) error {
	if err := v.validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "wheel-*.writing")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// All mutable state below belongs to the Viva UI thread.
type wheelPage struct {
	path      string
	cfg       wheelConfig
	inv       *app.Invalidator
	stop      func()
	epoch     uint64
	popup     bool
	popupDone chan struct{}
	note      string
	picker    instancePathPicker
	dark      func() bool
	drag      ui.DragState
	rowIDs    [8]gfx.ID
	memberIDs [16]gfx.ID
	apps      []wheelApp
	appFilter string
	groupName string
	groupFor  int // 正在新建分组的条目序号，-1 表示没有
	renaming  int // 正在改名的条目序号，-1 表示没有
	selected  int // 预览里点选的槽位，-1 表示没有选中
}

func newWheelPage(root string, inv *app.Invalidator) *wheelPage {
	w := &wheelPage{path: filepath.Join(root, "state", "guixu-wheel.json"), inv: inv, apps: wheelAppCatalog(root), groupFor: -1, renaming: -1, selected: -1}
	v, err := loadWheel(w.path)
	if err != nil {
		w.note = "无法加载轮盘配置：" + err.Error()
		return w
	}
	w.cfg = v
	if v.Enabled {
		if err = w.listen(); err != nil {
			w.cfg.Enabled = false
			w.note = "无法启用轮盘：" + err.Error()
		}
	}
	return w
}
func (w *wheelPage) close() {
	w.epoch++
	// Stop new trigger requests before cancelling visible or starting popups.
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
	if done := w.popupDone; done != nil {
		// The display goroutine may not have entered ShowStyled yet. Keep
		// cancelling until that worker finishes, including this scheduling gap.
		deadline := time.Now().Add(time.Second)
		for {
			quickwheel.ClosePopup()
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				return
			}
		}
	}
	quickwheel.ClosePopup()
}
func (w *wheelPage) listen() error {
	w.epoch++
	gen := w.epoch
	stop, err := quickwheel.Start(func(x, y int) {
		done := make(chan struct{})
		if w.inv.Post(func() {
			if gen != w.epoch || w.popup {
				close(done)
				return
			}
			w.show(x, y, false, done)
		}) {
			<-done
		}
	})
	if err == nil {
		w.stop = stop
	}
	return err
}

func (w *wheelPage) items(entries []wheelEntry, preview bool, gen uint64) []quickwheel.Item {
	items := make([]quickwheel.Item, len(entries))
	for i, a := range entries {
		items[i] = quickwheel.Item{Path: a.Path, Label: a.Label, Feature: a.Feature, Logo: wheelLogo(a)}
		if len(a.Children) > 0 {
			items[i].Children = w.items(a.Children, preview, gen)
		} else if !preview {
			items[i].Run = func() {
				w.inv.Post(func() {
					if w.epoch != gen {
						return
					}
					go func() {
						err := launchWheelEntry(a, w.apps)
						w.inv.Post(func() {
							if err != nil {
								w.note = "启动 " + a.Label + " 失败：" + err.Error()
							} else {
								w.note = "已提交启动请求：" + a.Label
							}
						})
					}()
				})
			}
		}
	}
	return items
}

// Called on the UI thread; the native message loop must never block it.
func (w *wheelPage) show(x, y int, preview bool, done chan struct{}) {
	w.popup = true
	items := w.items(w.cfg.Apps, preview, w.epoch)
	dark := w.dark != nil && w.dark()
	finished := make(chan struct{})
	w.popupDone = finished
	go func() {
		defer close(finished)
		err := quickwheel.ShowStyled(x, y, items, dark)
		w.inv.Post(func() {
			w.popup = false
			if err != nil {
				w.note = "轮盘窗口：" + err.Error()
			}
		})
		if !preview {
			go workset.Trim() // 一轮渲染的页不该留在账上：收起即交还
		}
		if done != nil {
			close(done)
		}
	}()
}

// reorder 把 from 位置的条目挪到 to，中间的条目顺移。
func reorder(list []wheelEntry, from, to int) []wheelEntry {
	v := slices.Clone(list)
	entry := v[from]
	if from < to {
		copy(v[from:to], v[from+1:to+1])
	} else {
		copy(v[to+1:from+1], v[to:from])
	}
	v[to] = entry
	return v
}

func (w *wheelPage) move(from, to int) {
	if from == to {
		return
	}
	v := w.cfg
	v.Apps = reorder(v.Apps, from, to)
	w.apply(v)
}

// moveChild 在分组内部重排成员。
func (w *wheelPage) moveChild(group, from, to int) {
	if group < 0 || group >= len(w.cfg.Apps) || from == to {
		return
	}
	children := w.cfg.Apps[group].Children
	if to < 0 || to >= len(children) {
		return
	}
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	v.Apps[group].Children = reorder(children, from, to)
	w.apply(v)
}

// drop 处理一次拖放：预览格子之间按 wheelMerge 的规矩走；选中分组内的成员互拖则组内重排。
func (w *wheelPage) drop(source, target gfx.ID) {
	from, to := slices.Index(w.rowIDs[:], source), slices.Index(w.rowIDs[:], target)
	if from >= 0 && to >= 0 {
		w.wheelMerge(from, to)
		return
	}
	from, to = slices.Index(w.memberIDs[:], source), slices.Index(w.memberIDs[:], target)
	if from < 0 || to < 0 || from == to {
		return
	}
	i := w.selected
	if i < 0 || i >= len(w.cfg.Apps) {
		return
	}
	if n := len(w.cfg.Apps[i].Children); from < n && to < n {
		w.moveChild(i, from, to)
	}
}

// wheelMerge 是一次格子间拖放的落点规矩：拖到空槽只挪位置；拖到分组并入该组；
// 拖到普通条目则两格并成一个新分组，组名沿用目标格。封顶与去重交给 validate。
func (w *wheelPage) wheelMerge(from, to int) {
	if from == to || from < 0 || from >= len(w.cfg.Apps) || to < 0 {
		return
	}
	if to >= len(w.cfg.Apps) {
		w.move(from, len(w.cfg.Apps)-1)
		return
	}
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	src := v.Apps[from]
	v.Apps = slices.Delete(v.Apps, from, from+1)
	if from < to {
		to--
	}
	tgt := v.Apps[to]
	adds := []wheelEntry{src}
	if src.Children != nil {
		adds = src.Children
	}
	group := wheelEntry{Label: tgt.Label}
	if tgt.Children != nil {
		group.Children = append(slices.Clone(tgt.Children), adds...)
	} else {
		group.Children = append([]wheelEntry{tgt}, adds...)
	}
	v.Apps[to] = group
	w.apply(v)
}

// addAt 把新条目插进选中的槽位；条目列表是紧凑的，靠后的空位实际落在第一个空位。
func (w *wheelPage) addAt(a wheelEntry, at int) {
	v := w.cfg
	if at > len(v.Apps) {
		at = len(v.Apps)
	}
	v.Apps = slices.Insert(slices.Clone(v.Apps), at, a)
	w.apply(v)
}

// renameEntry 就地改一个槽位的名称；分组名同时是它的添加目标名。
func (w *wheelPage) renameEntry(i int, name string) {
	if i < 0 || i >= len(w.cfg.Apps) {
		return
	}
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	v.Apps[i].Label = name
	w.apply(v)
}

// placeEntry 把新条目放到当前添加目标：分组目标并入组内，空槽位插进主轮盘该位置。
func (w *wheelPage) placeEntry(a wheelEntry, dest string) {
	if dest != "" {
		w.add(a, dest)
		return
	}
	w.addAt(a, w.selected)
}
func (w *wheelPage) apply(v wheelConfig) {
	if err := v.validate(); err != nil {
		w.note = err.Error()
		return
	}
	starting := v.Enabled && w.stop == nil
	if starting {
		if err := w.listen(); err != nil {
			w.note = err.Error()
			return
		}
	}
	if err := saveWheel(w.path, v); err != nil {
		if starting {
			w.close()
		}
		w.note = "未保存：" + err.Error()
		return
	}
	if !v.Enabled && w.stop != nil {
		w.close()
	}
	w.cfg = v
	w.note = "设置已保存"
}
func (w *wheelPage) group(name string) int {
	return slices.IndexFunc(w.cfg.Apps, func(a wheelEntry) bool { return a.Children != nil && a.Label == name })
}

func (w *wheelPage) add(a wheelEntry, dest string) {
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	if dest == "" {
		v.Apps = append(v.Apps, a)
	} else {
		i := w.group(dest)
		if i < 0 {
			w.note = "目标分组已移除"
			return
		}
		v.Apps[i].Children = append(slices.Clone(v.Apps[i].Children), a)
	}
	w.apply(v)
}

func (w *wheelPage) putInGroup(i int, name string) {
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	a := v.Apps[i]
	if j := w.group(name); j >= 0 {
		v.Apps[j].Children = append(slices.Clone(v.Apps[j].Children), a)
		v.Apps = slices.Delete(v.Apps, i, i+1)
	} else {
		v.Apps[i] = wheelEntry{Label: name, Children: []wheelEntry{a}}
	}
	w.apply(v)
}

// dropMember 把成员移出分组，分组空了就连同分组一起撤掉。
func (w *wheelPage) dropMember(i, j int) {
	v := w.cfg
	v.Apps = slices.Clone(v.Apps)
	if len(v.Apps[i].Children) == 1 {
		v.Apps = slices.Delete(v.Apps, i, i+1)
		if len(v.Apps) == 0 {
			v.Enabled = false
		}
	} else {
		v.Apps[i].Children = slices.Delete(slices.Clone(v.Apps[i].Children), j, j+1)
	}
	w.apply(v)
}

// targets 是可选的添加位置：主轮盘在前，其后是每个分组。
func (w *wheelPage) targets() []string {
	out := []string{""}
	for _, a := range w.cfg.Apps {
		if a.Children != nil {
			out = append(out, a.Label)
		}
	}
	return out
}

// full 报告某个添加位置是否已经放满（顶层 8 槽、分组 16 员）。
func (w *wheelPage) full(dest string) bool {
	if dest == "" {
		return len(w.cfg.Apps) >= 8
	}
	i := w.group(dest)
	return i < 0 || len(w.cfg.Apps[i].Children) >= 16
}

func wheelDestName(dest string) string {
	if dest == "" {
		return "主轮盘"
	}
	return dest
}

// matchedApps 按筛选词过滤可添加的归墟应用与 Windows 系统工具。
func (w *wheelPage) matchedApps() []wheelApp {
	needle := strings.ToLower(strings.TrimSpace(w.appFilter))
	if needle == "" {
		return w.apps
	}
	var out []wheelApp
	for _, a := range w.apps {
		if strings.Contains(strings.ToLower(a.Label), needle) || strings.Contains(strings.ToLower(a.ID), needle) {
			out = append(out, a)
		}
	}
	return out
}

// wheelInitial 取名称首字，作为没有美术时的占位字符。
func wheelInitial(label string) string {
	for _, r := range strings.TrimSpace(label) {
		return strings.ToUpper(string(r))
	}
	return "项"
}

// wheelFallback 是没有美术时的占位字符。
func wheelFallback(a wheelEntry) string {
	switch {
	case a.Children != nil:
		return "组"
	case systemtool.IsShortcut(a.Feature):
		return wheelInitial(a.Label)
	case a.Feature != "":
		return "归"
	default:
		return wheelInitial(a.Label)
	}
}

// wheelKind 是条目卡片右侧的类型徽标。
func wheelKind(a wheelEntry) string {
	switch {
	case a.Children != nil:
		return "分组"
	case systemtool.IsShortcut(a.Feature):
		return "系统工具"
	case a.Feature == spec.WheelWindow:
		return "归墟窗口"
	case a.Feature != "":
		return "归墟应用"
	default:
		return "本机 EXE"
	}
}

// wheelDetail 是条目卡片的说明行。
func (w *wheelPage) wheelDetail(a wheelEntry) string {
	switch {
	case a.Children != nil:
		return fmt.Sprintf("%d / 16 项", len(a.Children))
	case a.Feature == spec.WheelWindow:
		return "恢复归墟主窗口，不切换当前页面"
	case a.Feature != "":
		if slices.ContainsFunc(w.apps, func(app wheelApp) bool { return app.ID == a.Feature }) {
			if systemtool.IsShortcut(a.Feature) {
				return "直接打开 Windows 系统工具"
			}
			if s, ok := spec.Get(a.Feature); ok && s.QuickVerb != "" {
				if act, ok := engine.ActionByVerb(s, s.QuickVerb); ok {
					return "归墟托管 · 点击直接" + act.Label
				}
			}
			return "归墟托管 · 启动当前生效版本"
		}
		if s, ok := spec.Get(a.Feature); ok && s.Process.Headless {
			return "归墟托管 · 无驻留形态，由命令行/智能体按需调用"
		}
		return "旧页面入口 · 无法启动，请改选归墟应用"
	default:
		return a.Path
	}
}

// logoSlot 画条目图标：有目录美术就用美术，否则用中性底加占位字符，卡片不会空白。
func (w *wheelPage) logoSlot(c ui.C, id, fallback string, size float32) {
	ui.Row(c).Size(size, size).Shrink(0).Children(func() {
		if gx.Logo(c, id, size) {
			return
		}
		ui.Row(c).Fill().Radius(size / 4).Background(c.Theme().Muted).Items(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, fallback).FontSize(c.Theme().Metrics.ScaledText(12)).Color(c.Theme().MutedForeground)
		})
	})
}

func (w *wheelPage) view(c ui.C) {
	if w.groupFor >= len(w.cfg.Apps) {
		w.groupFor = -1
	}
	if w.renaming >= len(w.cfg.Apps) {
		w.renaming = -1
	}
	managementPage(c, "quickwheel", "桌面工具", "快捷轮盘", "长按右键呼出轮盘，松手后保留。悬停分组展开成员，左键执行；点中心、盘外或按 Esc 关闭。", nil, func(string) {
		w.previewSection(c)
		w.slotSection(c)
	})
}

// previewSection 是设置页的主角：八槽位一屏看全，启停、预览与状态徽标就摆在旁边——所见即所转。
func (w *wheelPage) previewSection(c ui.C) {
	enabled := w.stop != nil
	managementSection(c, "轮盘预览", func() {
		ui.Row(c).FillWidth().Gap(14).Items(ui.Start).Children(func() {
			ui.Column(c).Basis(0).Grow(3).Gap(8).Children(func() {
				ui.Wrap(c, "八个格子就是轮盘的八个槽位。点一格选中它，在下方就地编辑或添加；把一格拖到另一格即并成分组。").Muted()
				ui.Grid(c.Key("wheel-grid"), 132).FillWidth().Gap(8).Children(func() {
					for i := range 8 {
						w.slotCell(c.Key(fmt.Sprintf("slot%d", i+1)), i)
					}
				})
			})
			ui.Column(c).Basis(0).Grow(2).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					if enabled {
						gx.Badge(c, "已启用 · 正在监听右键", gx.BadgeAccent)
					} else {
						ui.Badge(c, "未启用").Secondary()
					}
					if w.popup {
						gx.Badge(c, "轮盘窗口打开中", gx.BadgeAccent)
					} else {
						ui.Badge(c, "未在预览").Secondary()
					}
				})
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					ui.Badge(c, fmt.Sprintf("%d / 8 项", len(w.cfg.Apps))).Secondary()
					if groups := len(w.targets()) - 1; groups > 0 {
						ui.Badge(c, fmt.Sprintf("%d 个分组", groups)).Secondary()
					}
				})
				if enabled {
					// 钩子实况：徽章只代表配置开着，这里才是线程真在收事件。
					ui.Wrap(c, quickwheel.Diag()).Muted()
				}
				label := "启用轮盘"
				if enabled {
					label = "停用轮盘"
				}
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					if ui.Button(c.Key("toggle"), label).Disabled(len(w.cfg.Apps) == 0).Clicked() {
						v := w.cfg
						v.Enabled = !enabled
						w.apply(v)
					}
					if ui.Button(c.Key("preview"), "预览轮盘").Outline().Disabled(w.popup || len(w.cfg.Apps) == 0).Clicked() {
						if x, y, ok := quickwheel.CursorPos(); ok {
							w.show(x, y, true, nil)
						} else {
							w.note = "无法定位鼠标"
						}
					}
				})
				ui.Wrap(c, "清空条目会自动停用；预览不会启动任何条目。").Muted()
				if w.note != "" {
					ui.Wrap(c, w.note)
				}
			})
		})
	})
}

// slotCell 画一格槽位：占用格显图标、名称与类型（分组再挂成员角标），空格显虚线加号；点选进入编辑区，拖动改序或成组。
func (w *wheelPage) slotCell(c ui.C, i int) {
	id := ui.ID(c)
	w.rowIDs[i] = id
	filled := i < len(w.cfg.Apps)
	cell := ui.Column(c).FillWidth().MinHeight(96).Gap(6).Pad(10).Radius(10)
	switch {
	case filled:
		cell = cell.Background(c.Theme().Card).Border(1, c.Theme().Border)
	default:
		cell = cell.Background(c.Theme().Muted).Border(1, c.Theme().Border).Dashed()
	}
	if w.selected == i {
		cell = cell.Border(2, c.Theme().Primary)
	}
	if filled {
		a := w.cfg.Apps[i]
		cell = cell.HitWith(id, fmt.Sprintf("轮盘槽位 %d：%s", i+1, a.Label), gfx.HitOptions{Role: gfx.RoleButton, Selected: w.selected == i}).DragSource(&w.drag).DropTarget(&w.drag, nil, w.drop)
		cell.Tooltip("点选编辑；拖到另一格即并成分组")
		cell.Children(func() {
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				w.logoSlot(c, a.Feature, wheelFallback(a), 28)
				ui.Column(c).Basis(0).Grow(1).Gap(2).Children(func() {
					ui.Text(c, a.Label).Bold().Ellipsis()
					ui.Text(c, wheelKind(a)).Muted().Ellipsis()
				})
			})
			if a.Children != nil {
				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					ui.Badge(c, fmt.Sprintf("组 · %d", len(a.Children))).Secondary()
				})
			}
		})
	} else {
		cell = cell.HitWith(id, fmt.Sprintf("空轮盘槽位 %d", i+1), gfx.HitOptions{Role: gfx.RoleButton, Selected: w.selected == i}).DropTarget(&w.drag, nil, w.drop)
		cell.Tooltip("点选后可直接往这里添加应用")
		cell.Children(func() {
			ui.Row(c).FillWidth().Grow(1).Items(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, "+").FontSize(c.Theme().Metrics.ScaledText(22)).Color(c.Theme().MutedForeground)
			})
			ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("空槽位 %d", i+1)).Muted()
			})
		})
	}
	if cell.Clicked() {
		w.selected, w.groupFor, w.renaming = i, -1, -1
	}
}

// slotSection 是选中槽位的就地编辑区：没选中就整段不画，页底不再有固定的“添加应用”大段。
func (w *wheelPage) slotSection(c ui.C) {
	i := w.selected
	if i < 0 || i > 7 {
		return
	}
	managementSection(c, fmt.Sprintf("槽位 %d", i+1), func() {
		if i >= len(w.cfg.Apps) {
			w.emptySlotPanel(c)
			return
		}
		w.slotPanel(c, i, w.cfg.Apps[i])
	})
}

// emptySlotPanel 说清空槽位的落点：条目列表紧凑排列，新条目落在第一个空位。
func (w *wheelPage) emptySlotPanel(c ui.C) {
	ui.Wrap(c, fmt.Sprintf("这一格还空着。轮盘条目紧凑排列，新条目会落在第一个空位（第 %d 格）。", len(w.cfg.Apps)+1))
	w.slotPicker(c, "")
}

// slotPanel 就地编辑一个占用槽位：内容一览、移除、重命名、设为分组；分组则把成员与“向组内添加”就地摆出。
func (w *wheelPage) slotPanel(c ui.C, i int, a wheelEntry) {
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		w.logoSlot(c, a.Feature, wheelFallback(a), 34)
		ui.Column(c).Basis(0).Grow(1).Gap(2).Children(func() {
			ui.Text(c, a.Label).Bold().Ellipsis()
			ui.Text(c, w.wheelDetail(a)).Muted().Ellipsis()
		})
		ui.Badge(c, wheelKind(a)).Secondary().Shrink(0)
	})
	ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		if ui.Button(c.Key("remove"), "移除").Ghost().Small().Clicked() {
			v := w.cfg
			v.Apps = slices.Delete(slices.Clone(v.Apps), i, i+1)
			if len(v.Apps) == 0 {
				v.Enabled = false
			}
			w.groupFor, w.renaming = -1, -1
			w.apply(v)
		}
		if a.Children == nil {
			if ui.Button(c.Key("make-group"), "设为分组").Outline().Small().Clicked() {
				w.groupFor, w.groupName, w.renaming = i, "", -1
			}
		}
		if ui.Button(c.Key("rename"), "重命名").Ghost().Small().Clicked() {
			w.renaming, w.groupName, w.groupFor = i, a.Label, -1
		}
	})
	if w.groupFor == i && a.Children == nil {
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.TextField(c.Key("group-name"), &w.groupName, "新分组名称", "已有同名分组则并入该组").Grow(1)
			if ui.Button(c.Key("group-ok"), "确定").Small().Disabled(strings.TrimSpace(w.groupName) == "").Clicked() {
				w.putInGroup(i, strings.TrimSpace(w.groupName))
				w.groupFor, w.groupName = -1, ""
			}
			if ui.Button(c.Key("group-cancel"), "取消").Ghost().Small().Clicked() {
				w.groupFor = -1
			}
		})
	}
	if w.renaming == i {
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.TextField(c.Key("rename-field"), &w.groupName, "新的名称", "分组改名后，添加目标同步改名").Grow(1)
			if ui.Button(c.Key("rename-ok"), "确定").Small().Disabled(strings.TrimSpace(w.groupName) == "").Clicked() {
				w.renameEntry(i, strings.TrimSpace(w.groupName))
				w.renaming = -1
			}
			if ui.Button(c.Key("rename-cancel"), "取消").Ghost().Small().Clicked() {
				w.renaming = -1
			}
		})
	}
	if a.Children != nil {
		ui.Divider(c)
		ui.Text(c, fmt.Sprintf("组内 %d / 16 项 · 拖动成员可重排", len(a.Children))).Muted()
		w.memberIDs = [16]gfx.ID{}
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for j, child := range a.Children {
				w.memberRow(c.Key(child.key()), i, child, j)
			}
		})
		if w.full(a.Label) {
			ui.Wrap(c, fmt.Sprintf("分组「%s」已有 16 项，先移出成员再添加。", a.Label))
		}
		w.slotPicker(c, a.Label)
		return
	}
	ui.Wrap(c, "这一格只有一个条目；想让它转开一串应用，点「设为分组」，或把它拖到另一格上即并成分组。").Muted()
}

// memberRow 是组内一个成员：拖动重排，移出即退（组空随之撤组）。
func (w *wheelPage) memberRow(c ui.C, group int, a wheelEntry, j int) {
	id := ui.ID(c)
	w.memberIDs[j] = id
	row := ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Pad(8).Radius(8).
		Background(c.Theme().Card).Border(1, c.Theme().Border)
	row = row.Hit(id, "组内成员："+a.Label).DragSource(&w.drag).DropTarget(&w.drag, nil, w.drop)
	row.Children(func() {
		w.logoSlot(c, a.Feature, wheelFallback(a), 22)
		ui.Column(c).Basis(0).Grow(1).Children(func() {
			ui.Text(c, a.Label).Bold().Ellipsis()
			ui.Text(c, w.wheelDetail(a)).Muted().Ellipsis()
		})
		if ui.Button(c.Key("remove-member"), "移出分组").Ghost().Small().Clicked() {
			w.dropMember(group, j)
		}
	})
}

// slotPicker 是就地添加的应用选择器：目标就是当前槽位——空串表示插入主轮盘，其余是分组名。
func (w *wheelPage) slotPicker(c ui.C, dest string) {
	full := w.full(dest)
	ui.Divider(c)
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Column(c).Basis(0).Grow(1).Gap(2).Children(func() {
			ui.Text(c, "本机程序").Bold()
			ui.Text(c, "选择 .exe 文件，轮盘按文件图标显示它。").Muted()
		})
		if ui.Button(c.Key("add-exe"), "选择 EXE…").Disabled(w.picker.busy || full).Clicked() {
			w.pickExe()
		}
	})
	ui.Divider(c)
	matched := w.matchedApps()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, "添加条目").Bold()
		ui.Badge(c, fmt.Sprintf("%d / %d", len(matched), len(w.apps))).Secondary()
		ui.TextField(c.Key("app-filter"), &w.appFilter, "筛选", "按名称筛选应用或系统工具").Width(180)
	})
	if len(matched) == 0 {
		ui.Wrap(c, "没有匹配的条目，清空筛选词可查看全部。").Muted()
		return
	}
	taken := wheelKeys(w.cfg.Apps)
	ui.Wrap(c, "标为「已在轮盘」的条目不能重复添加；要从分组里挪出，先在组内点「移出分组」再添加到主轮盘。").Muted()
	// 系统工具在共享目录末尾；筛选保序，显示时把短列表放在前面。
	firstTool := slices.IndexFunc(matched, func(a wheelApp) bool { return systemtool.IsShortcut(a.ID) })
	if firstTool >= 0 {
		w.pickerGroup(c, "system-tools-grid", systemtool.GroupLabel, "添加系统工具：", matched[firstTool:], dest, full, taken)
		matched = matched[:firstTool]
	}
	if len(matched) > 0 {
		w.pickerGroup(c, "app-grid", "归墟应用", "添加归墟应用：", matched, dest, full, taken)
	}
}

func (w *wheelPage) pickerGroup(c ui.C, key, title, action string, entries []wheelApp, dest string, full bool, taken map[string]bool) {
	ui.Text(c, title).Bold()
	ui.Grid(c.Key(key), 216).FillWidth().Gap(8).Children(func() {
		for _, a := range entries {
			w.appCard(c, a, action, dest, full, taken)
		}
	})
}

// appCard 点击即把所选条目加入当前槽位或分组；已在盘上或目标已满时只展示状态，不做成可点的添加按钮。
func (w *wheelPage) appCard(c ui.C, a wheelApp, action, dest string, full bool, taken map[string]bool) {
	key := c.Key("app:" + a.ID)
	exists := taken["feature:"+a.ID]
	canAdd := !exists && !full
	card := ui.Row(key).FillWidth().Gap(8).Items(ui.Center).Pad(8).Radius(8).
		Background(c.Theme().Card).Border(1, c.Theme().Border)
	if canAdd {
		card = card.HitWith(ui.ID(key), action+a.Label, gfx.HitOptions{Role: gfx.RoleButton})
		card = card.Tooltip("添加到" + wheelDestName(dest))
	}
	card.Children(func() {
		w.logoSlot(key, a.ID, wheelInitial(a.Label), 22)
		ui.Text(key, a.Label).Basis(0).Grow(1).Ellipsis()
		switch {
		case exists:
			ui.Text(key, "已在轮盘").Muted()
		case full:
			ui.Text(key, "已满").Muted()
		default:
			ui.Text(key, "添加").Color(c.Theme().Primary)
		}
	})
	if canAdd && card.Clicked() {
		w.placeEntry(wheelEntry{Label: a.Label, Feature: a.ID}, dest)
	}
}

// pickExe 在后台线程打开系统文件对话框，结果回到 UI 线程写入轮盘。
func (w *wheelPage) pickExe() {
	slot := w.selected
	dest := ""
	if slot >= 0 && slot < len(w.cfg.Apps) && w.cfg.Apps[slot].Children != nil {
		dest = w.cfg.Apps[slot].Label
	}
	w.picker.start(func(fn func()) { w.inv.Post(fn) }, func() (string, error) {
		files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择启动程序", Filters: []app.FileFilter{{Name: "Windows 应用程序", Pattern: "*.exe"}}})
		if err != nil {
			return "", err
		}
		if len(files) != 1 {
			return "", errors.New("请选择一个应用程序")
		}
		return files[0], nil
	}, func(path string, err error) {
		if err != nil {
			w.note = err.Error()
			return
		}
		a := wheelEntry{Label: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), Path: path}
		if dest != "" {
			w.add(a, dest)
			return
		}
		w.addAt(a, slot)
	})
}
