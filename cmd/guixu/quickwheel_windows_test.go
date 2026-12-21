package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

// wheelClicker 按可访问性标签点按钮，每次点完重绘一帧。
func wheelClicker(t *testing.T, d *app.Driver) func(string) {
	return func(label string) {
		t.Helper()
		for _, h := range d.Snapshot().Hits {
			if h.Label == label {
				if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("missing action: " + label)
	}
}

func TestQuickwheelConfigAndManagement(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state", "guixu-wheel.json")
	v, err := loadWheel(path)
	if err != nil || v.Enabled || len(v.Apps) != 4 || v.Apps[0].Label != "网络工具" {
		t.Fatal(v, err)
	}
	custom := wheelEntry{Label: "程序 A", Path: filepath.Join(root, "应用 A.exe")}
	v = wheelConfig{false, []wheelEntry{custom}}
	if err := saveWheel(path, v); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []wheelConfig{{true, nil}, {false, []wheelEntry{custom, custom}}, {true, []wheelEntry{{Label: "命令", Path: "calc"}}}} {
		if err := saveWheel(path, bad); err == nil {
			t.Fatal("accepted invalid config", bad)
		}
	}
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	if !reflect.DeepEqual(w.cfg, v) || w.stop != nil {
		t.Fatal(w.cfg, w.note)
	}
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 720, Height: 900}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := s.Screenshot(filepath.Join(dir, "quickwheel-settings.png")); err != nil {
			t.Fatal(err)
		}
	}
	// 新布局：先点选槽格，下方编辑区才出现「移除」；移除最后一条会自动停用。
	click := wheelClicker(t, d)
	click("轮盘槽位 1：程序 A")
	click("移除")
	got, err := loadWheel(path)
	if err != nil || got.Enabled || len(got.Apps) != 0 {
		t.Fatal(got, err)
	}
}

// TestQuickwheelDefaultPresetGroups 验证首启预设就是当前调整后的四组：顺序、
// 名称、成员与成员顺序逐项对齐，且成员都能在轮盘目录里找到。
func TestQuickwheelDefaultPresetGroups(t *testing.T) {
	root := t.TempDir()
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	if w.note != "" {
		t.Fatal(w.note)
	}
	win := os.Getenv("SystemRoot")
	want := []wheelEntry{
		{Label: "网络工具", Children: []wheelEntry{
			{Label: "网络测试", Feature: spec.FeatureNettest},
			{Label: "测网速", Feature: spec.FeatureSpeedtest},
			{Label: "局域网扫描", Feature: spec.FeatureLan},
			{Label: "IP 查看", Feature: spec.FeaturePublicIP},
			{Label: "Wi-Fi 密码", Feature: spec.FeatureWiFi},
			{Label: "释放端口", Feature: spec.FeaturePortKill},
			{Label: "端口探测", Feature: spec.FeaturePortscan},
			{Label: "局域网快传", Feature: spec.FeatureFileshare},
		}},
		{Label: "系统工具", Children: []wheelEntry{
			{Label: "记事本", Path: filepath.Join(win, "System32", "notepad.exe")},
			{Label: "计算器", Path: filepath.Join(win, "System32", "calc.exe")},
			{Label: "文件管理器", Path: filepath.Join(win, "explorer.exe")},
			{Label: "系统 hosts 文件", Feature: "system:hosts"},
			{Label: "控制面板", Feature: "system:control"},
			{Label: "计算机管理", Feature: "system:compmgmt"},
			{Label: "网络适配器管理", Feature: "system:network"},
			{Label: "注册表编辑器", Feature: "system:regedit"},
			{Label: "系统环境变量", Feature: "system:env"},
			{Label: "Windows 防火墙", Feature: "system:firewall"},
			{Label: wheelWindowLabel, Feature: spec.WheelWindow},
			{Label: "Arke 文件管理器", Feature: spec.AppArke},
			{Label: "电脑系统信息", Feature: spec.FeatureSysInfo},
			{Label: "任务栏透明", Feature: spec.FeatureTaskbarTB},
			{Label: "HEU KMS Activator", Feature: spec.AppHEUKMS},
			{Label: "MangoDisk", Feature: spec.AppMangoDisk},
		}},
		{Label: "开发日常", Children: []wheelEntry{
			{Label: "微信 ClawBot", Feature: spec.FeatureWechat},
			{Label: "JSON 格式化", Feature: spec.FeatureJSON},
			{Label: "二维码生成", Feature: spec.FeatureQRCode},
			{Label: "内置终端", Feature: spec.FeatureTerminal},
			{Label: "BC 卸载工具", Feature: spec.AppBcu},
			{Label: "CC Switch", Feature: spec.AppCCSwitch},
			{Label: "CrossDesk 远程桌面", Feature: spec.AppCrossdesk},
			{Label: "FlClash 代理", Feature: spec.AppFlClash},
			{Label: "DBX", Feature: spec.AppDbx},
			{Label: "Paseo 编排器", Feature: spec.AppPaseo},
			{Label: "Motty", Feature: spec.AppMotty},
			{Label: "OpenIDEA", Feature: spec.AppOpenIDEA},
			{Label: "Argus 任务管理器", Feature: spec.AppArgus},
			{Label: "WSL 子系统", Feature: spec.FeatureWSL},
			{Label: "sniplite 截图贴图", Feature: spec.AppSniplite},
			{Label: "环境检查", Feature: spec.FeatureEnvCheck},
		}},
		{Label: "图片视频", Children: []wheelEntry{
			{Label: "果核看图", Feature: spec.AppGuoheView},
			{Label: "Bili23 Downloader", Feature: spec.AppBili23},
			{Label: "escrcpy", Feature: spec.AppEscrcpy},
			{Label: "Recordly", Feature: spec.PkgRecordly},
			{Label: "Douzy", Feature: spec.PkgDouzy},
			{Label: "EarTrumpet", Feature: spec.PkgEarTrumpet},
			{Label: "PicLite 图轻", Feature: spec.AppPicLite},
			{Label: "iPhoneMirror 苹果投屏", Feature: spec.AppIPhoneMirror},
			{Label: "MarkerOn 屏幕标注", Feature: spec.AppMarkeron},
			{Label: "ZenLink", Feature: spec.AppZenLink},
			{Label: "Keyviz", Feature: spec.AppKeyviz},
		}},
	}
	if !reflect.DeepEqual(w.cfg.Apps, want) {
		t.Fatalf("默认预设与当前调整后的四组不一致：\n got=%+v\nwant=%+v", w.cfg.Apps, want)
	}
	known := map[string]bool{}
	for _, a := range w.apps {
		known[a.ID] = true
	}
	for _, group := range w.cfg.Apps {
		for _, child := range group.Children {
			if child.Feature != "" && !known[child.Feature] {
				t.Errorf("预设成员 %s（%s）不在轮盘可选目录中", child.Label, child.Feature)
			}
		}
	}
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 720, Height: 1200}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Driver().Paint(); err != nil {
		t.Fatal(err)
	}
	for i, group := range want {
		if _, err := s.Locate(fmt.Sprintf("轮盘槽位 %d：%s", i+1, group.Label)); err != nil {
			t.Fatalf("首启预览缺少预设分组：%v", err)
		}
	}
}

func TestQuickwheelIgnoresLegacyEnableAndPersistsOrder(t *testing.T) {
	root := t.TempDir()
	a := wheelEntry{Label: "A", Path: filepath.Join(root, "A.exe")}
	b := wheelEntry{Label: "B", Path: filepath.Join(root, "B.exe")}
	c := wheelEntry{Label: "C", Path: filepath.Join(root, "C.exe")}
	old := filepath.Join(root, "state", "quickwheel.json")
	if err := saveWheel(old, wheelConfig{true, []wheelEntry{a}}); err != nil {
		t.Fatal(err)
	}
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	if w.cfg.Enabled || w.stop != nil {
		t.Fatal("legacy opt-in activated the new wheel")
	}
	w.apply(wheelConfig{Apps: []wheelEntry{a, b, c}})
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 720, Height: 900}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	src, err := s.Locate("轮盘槽位 1：A")
	if err != nil {
		t.Fatal(err)
	}
	// 拖到空槽=挪位置：条目列表紧凑排列，落到队尾。
	dst, err := s.Locate("空轮盘槽位 4")
	if err != nil {
		t.Fatal(err)
	}
	// Press inside the icon slot, away from the card action buttons.
	if err := d.Press(src.Bounds.X+16, src.Bounds.Y+src.Bounds.Height/2, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	tx, ty := dst.Bounds.X+dst.Bounds.Width/2, dst.Bounds.Y+dst.Bounds.Height/2
	if err := d.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := d.Release(tx, ty, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	w.move(1, 0)
	got, err := loadWheel(w.path)
	if err != nil || !reflect.DeepEqual(got.Apps, []wheelEntry{c, b, a}) || got.Enabled {
		t.Fatal(got, err)
	}
}

// TestQuickwheelSlotDragGroups 验证「一槽拖到另一槽=成组」：目标格的名字成为组名，两格并入其中。
func TestQuickwheelSlotDragGroups(t *testing.T) {
	root := t.TempDir()
	a := wheelEntry{Label: "A", Path: filepath.Join(root, "A.exe")}
	b := wheelEntry{Label: "B", Path: filepath.Join(root, "B.exe")}
	c := wheelEntry{Label: "C", Path: filepath.Join(root, "C.exe")}
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	w.apply(wheelConfig{Apps: []wheelEntry{a, b, c}})
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 720, Height: 1200}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	src, err := s.Locate("轮盘槽位 1：A")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := s.Locate("轮盘槽位 2：B")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Press(src.Bounds.X+16, src.Bounds.Y+src.Bounds.Height/2, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	tx, ty := dst.Bounds.X+dst.Bounds.Width/2, dst.Bounds.Y+dst.Bounds.Height/2
	if err := d.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := d.Release(tx, ty, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	got, err := loadWheel(w.path)
	if err != nil || len(got.Apps) != 2 || got.Apps[0].Children == nil || got.Apps[0].Label != "B" ||
		len(got.Apps[0].Children) != 2 || got.Apps[0].Children[0].Label != "B" || got.Apps[0].Children[1].Label != "A" ||
		!reflect.DeepEqual(got.Apps[1], c) {
		t.Fatalf("drag onto another slot did not form a group: %+v (%v)", got, err)
	}
	// 移除一个分组槽=整组退盘，其余条目不受牵连（与旧「移除」口径一致）。
	click := wheelClicker(t, d)
	click("轮盘槽位 1：B")
	click("移除")
	got, err = loadWheel(w.path)
	if err != nil || len(got.Apps) != 1 || !reflect.DeepEqual(got.Apps[0], c) {
		t.Fatalf("removing the group slot lost the remaining entries: %+v (%v)", got, err)
	}
}

func TestQuickwheelRejectsNinthAppWithoutChangingConfig(t *testing.T) {
	root := t.TempDir()
	w := newWheelPage(root, new(app.Invalidator))
	var v wheelConfig
	for _, name := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		v.Apps = append(v.Apps, wheelEntry{Label: name, Path: filepath.Join(root, name+".exe")})
	}
	w.apply(v)
	v.Apps = append(v.Apps, wheelEntry{Label: "I", Path: filepath.Join(root, "I.exe")})
	w.apply(v)
	got, err := loadWheel(w.path)
	if err != nil || !reflect.DeepEqual(got.Apps, v.Apps[:8]) || !reflect.DeepEqual(w.cfg, got) {
		t.Fatal(got, w.cfg, err)
	}
}

func TestQuickwheelGroupRoundTripAndPreview(t *testing.T) {
	w := newWheelPage(t.TempDir(), new(app.Invalidator))
	defer w.close()
	exe := wheelEntry{Label: "记事本", Path: filepath.Join(os.Getenv("SystemRoot"), "System32", "notepad.exe")}
	w.apply(wheelConfig{Apps: []wheelEntry{exe}})
	w.putInGroup(0, "常用")
	f := wheelEntry{Label: "设置", Feature: "settings"}
	w.add(f, "常用")
	got, err := loadWheel(w.path)
	want := []wheelEntry{exe, f}
	if err != nil || !reflect.DeepEqual(got.Apps[0].Children, want) {
		t.Fatal(got, err)
	}
	for _, preview := range []bool{true, false} {
		group := w.items(got.Apps, preview, w.epoch)[0]
		if group.Run != nil || len(group.Children) != 2 || group.Children[0].Path != exe.Path || group.Children[1].Label != f.Label {
			t.Fatal(group)
		}
		for _, child := range group.Children {
			if (child.Run == nil) != preview {
				t.Fatal("incorrect preview action", child.Label)
			}
		}
	}
	w.add(f, "")
	if !reflect.DeepEqual(w.cfg, got) {
		t.Fatal("duplicate feature accepted")
	}
}

// TestQuickwheelManagementFlow drives the redesigned preview-first page end to end:
// selecting a slot reveals the in-place editor, an empty slot inserts a hosted
// entry at its position, the selected leaf turns into a group through the inline
// 设为分组 row, selecting the group slot routes the next add into that group,
// renaming follows the group, and member rows collapse it again.
func TestQuickwheelManagementFlow(t *testing.T) {
	root := t.TempDir()
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	w.apply(wheelConfig{Apps: []wheelEntry{{Label: "记事本", Path: filepath.Join(root, "notepad.exe")}}})
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 760, Height: 1600}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click := wheelClicker(t, d)
	added := map[string]bool{}
	pickApp := func() string {
		t.Helper()
		for _, h := range d.Snapshot().Hits {
			name := strings.TrimPrefix(h.Label, "添加归墟应用：")
			if name != h.Label && !added[name] {
				return name
			}
		}
		t.Fatal("missing hosted application card")
		return ""
	}
	addApp := func() string {
		t.Helper()
		name := pickApp()
		click("添加归墟应用：" + name)
		added[name] = true
		return name
	}
	saved := func() wheelConfig {
		t.Helper()
		got, err := loadWheel(w.path)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// 选中唯一的占用槽位：叶子条目只带编辑动作，不再出现页面底部添加段。
	click("轮盘槽位 1：记事本")
	click("设为分组")
	w.groupName = "常用"
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click("确定")
	got := saved()
	if len(got.Apps) != 1 || got.Apps[0].Label != "常用" || len(got.Apps[0].Children) != 1 {
		t.Fatalf("selected leaf did not turn into a group: %+v", got)
	}
	// 选中分组槽位 → 就地添加直接进组。
	click("轮盘槽位 1：常用")
	first := addApp()
	got = saved()
	if len(got.Apps[0].Children) != 2 || got.Apps[0].Children[1].Label != first || got.Apps[0].Children[1].Feature == "" {
		t.Fatalf("group slot did not route the add into the group: %+v", got)
	}
	// 选中空槽位 → 新条目插进主轮盘该位置。
	click("空轮盘槽位 2")
	second := addApp()
	got = saved()
	if len(got.Apps) != 2 || got.Apps[1].Label != second || got.Apps[1].Feature == "" {
		t.Fatalf("empty slot did not insert into the main wheel: %+v", got)
	}
	// 重命名分组，添加目标随名字走。
	click("轮盘槽位 1：常用")
	click("重命名")
	w.groupName = "常用组"
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click("确定")
	got = saved()
	if len(got.Apps) != 2 || got.Apps[0].Label != "常用组" || got.Apps[0].Children[0].Label != "记事本" {
		t.Fatalf("rename did not persist: %+v", got)
	}
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := s.Screenshot(filepath.Join(dir, "quickwheel-group.png")); err != nil {
			t.Fatal(err)
		}
	}
	// 成员逐个移出：最后一次连组一起撤，主轮盘条目不牵连。
	click("移出分组")
	got = saved()
	if len(got.Apps) != 2 || len(got.Apps[0].Children) != 1 || got.Apps[0].Children[0].Feature == "" {
		t.Fatalf("member row did not remove one member: %+v", got)
	}
	click("移出分组")
	got = saved()
	if len(got.Apps) != 1 || got.Apps[0].Label != second || got.Enabled {
		t.Fatalf("last member did not collapse the group: %+v", got)
	}
}

func TestQuickwheelEntryLogos(t *testing.T) {
	w := newWheelPage(t.TempDir(), new(app.Invalidator))
	defer w.close()
	exe := wheelEntry{Label: "记事本", Path: filepath.Join(os.Getenv("SystemRoot"), "notepad.exe")}
	if logo := wheelLogo(exe); logo != nil {
		t.Fatal("本机程序的美术应交给系统文件图标")
	}
	hosted := wheelEntry{Label: "快捷轮盘", Feature: spec.FeatureQuickwheel}
	logo := wheelLogo(hosted)
	if logo == nil || logo.Side < 2 || logo.Stride < logo.Side*4 || len(logo.Pix) < logo.Stride*(logo.Side-1)+logo.Side*4 {
		t.Fatalf("归墟应用条目缺少美术：%+v (id %s)", logo, hosted.Feature)
	}
	group := wheelEntry{Label: "常用", Children: []wheelEntry{hosted, exe}}
	items := w.items([]wheelEntry{group}, false, w.epoch)
	if items[0].Logo != nil || len(items[0].Children) != 2 {
		t.Fatalf("分组扇区不应带美术：%+v", items[0])
	}
	if items[0].Children[0].Logo == nil || items[0].Children[1].Logo != nil {
		t.Fatal("成员扇区没有带上各自的美术")
	}
}

func TestQuickwheelCloseDuringPopupStart(t *testing.T) {
	w := newWheelPage(t.TempDir(), new(app.Invalidator))
	w.cfg.Apps = []wheelEntry{{Label: "轮盘", Feature: "quickwheel"}}
	w.show(400, 400, false, nil)
	w.close()
	select {
	case <-w.popupDone:
	default:
		t.Fatal("popup worker outlived page shutdown")
	}
}

func TestQuickwheelSystemTools(t *testing.T) {
	w := newWheelPage(t.TempDir(), new(app.Invalidator))
	defer w.close()
	w.apply(wheelConfig{})
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 900, Height: 1600}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click := wheelClicker(t, d)
	tools := []wheelEntry{
		{Label: "系统 hosts 文件", Feature: "system:hosts"},
		{Label: "网络适配器管理", Feature: "system:network"},
		{Label: "系统环境变量", Feature: "system:env"},
		{Label: "控制面板", Feature: "system:control"},
		{Label: "注册表编辑器", Feature: "system:regedit"},
		{Label: "Windows 防火墙", Feature: "system:firewall"},
		{Label: "计算机管理", Feature: "system:compmgmt"},
	}
	click("空轮盘槽位 1")
	click("添加系统工具：" + tools[0].Label)
	click("轮盘槽位 1：" + tools[0].Label)
	click("设为分组")
	w.groupName = "系统管理"
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click("确定")
	click("轮盘槽位 1：系统管理")
	for _, tool := range tools[1:] {
		click("添加系统工具：" + tool.Label)
	}
	assertSaved := func() {
		t.Helper()
		got, err := loadWheel(w.path)
		if err != nil || len(got.Apps) != 1 || !reflect.DeepEqual(got.Apps[0].Children, tools) {
			t.Fatalf("七项系统工具应共用一个槽位：%+v, %v", got, err)
		}
	}
	assertSaved()
	click("空轮盘槽位 2")
	for _, h := range d.Snapshot().Hits {
		if strings.HasPrefix(h.Label, "添加系统工具：") {
			t.Fatalf("已在轮盘的系统工具仍显示为可添加：%s", h.Label)
		}
	}
	assertSaved()
}

// TestQuickwheelAddPickerSkipsExisting 复现「添加按钮点不动」：首启预设已收了
// 多数条目，选择器必须把已在盘上的条目标成不可添加，而不是画成“添加”后点不动。
func TestQuickwheelAddPickerSkipsExisting(t *testing.T) {
	root := t.TempDir()
	w := newWheelPage(root, new(app.Invalidator))
	defer w.close()
	page := ui.NewPage(ui.PageConfig{Invalidator: w.inv, View: w.view})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 900, Height: 1800}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click := wheelClicker(t, d)
	click("空轮盘槽位 5")
	hits := map[string]bool{}
	for _, h := range d.Snapshot().Hits {
		hits[h.Label] = true
	}
	if hits["添加归墟应用："+wheelWindowLabel] {
		t.Fatal("已在轮盘的「打开归墟」仍可点击添加")
	}
	if !hits["添加归墟应用：快捷轮盘"] {
		t.Fatal("未在轮盘的「快捷轮盘」应仍可添加")
	}
	click("添加归墟应用：快捷轮盘")
	got, err := loadWheel(w.path)
	if err != nil || len(got.Apps) != 5 || got.Apps[4].Feature != spec.FeatureQuickwheel {
		t.Fatalf("添加未在轮盘的条目失败：%+v, %v", got, err)
	}
}
