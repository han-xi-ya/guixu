package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/spec"
)

func TestTrayConfigRoundTrip(t *testing.T) {
	root := t.TempDir()
	entries := []TrayEntry{
		{Label: "AirSnip", Feature: "airsnip"},
		{Label: "notepad", Path: `C:\Windows\System32\notepad.exe`},
	}
	if err := SaveTrayEntries(root, entries); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTrayEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Feature != "airsnip" || got[1].Path != entries[1].Path {
		t.Fatalf("回读失真：%+v", got)
	}
	// 空清单显式落 []（机主主动清空≠从未配置，首启播种不再复活它）。
	if err := SaveTrayEntries(root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "state", trayConfigName)); err != nil {
		t.Fatalf("清空后应保留 [] 档：%v", err)
	}
	if got, err := LoadTrayEntries(root); err != nil || len(got) != 0 {
		t.Fatalf("[] 回读应为空清单：%+v %v", got, err)
	}
	if err := SeedTrayDefaults(root); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadTrayEntries(root); err != nil || len(got) != 0 {
		t.Fatalf("已清空者不该被播种复活：%+v %v", got, err)
	}
}

func TestSeedTrayDefaults(t *testing.T) {
	root := t.TempDir()
	if err := SeedTrayDefaults(root); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTrayEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{spec.FeaturePublicIP, spec.FeatureWiFi, spec.FeatureSpeedtest, spec.FeatureWechat, spec.FeatureFileshare, spec.FeatureSysInfo}
	if len(got) != len(want) {
		t.Fatalf("默认应 %d 项，得 %d：%+v", len(want), len(got), got)
	}
	for i, f := range want {
		if got[i].Feature != f {
			t.Fatalf("第 %d 项应为 %s，得 %+v", i+1, f, got[i])
		}
	}
	// 幂等：再播一次不动用户档。
	if err := SaveTrayEntries(root, got[:2]); err != nil {
		t.Fatal(err)
	}
	if err := SeedTrayDefaults(root); err != nil {
		t.Fatal(err)
	}
	if again, _ := LoadTrayEntries(root); len(again) != 2 {
		t.Fatalf("播种不该覆盖已有档：%+v", again)
	}
}

func TestTrayConfigRejectsBadFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "state", trayConfigName)
	// 解析不了要明说（红线 A2），不许折成空清单演没事。
	if err := os.WriteFile(path, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTrayEntries(root); err == nil || !strings.Contains(err.Error(), "解析失败") {
		t.Fatalf("坏档必须报错， got %v", err)
	}
	// 能解析但内容违例（相对路径）同样拒。
	if err := os.WriteFile(path, []byte(`[{"label":"x","path":"a.exe"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTrayEntries(root); err == nil {
		t.Fatal("相对路径必须拒")
	}
}

func TestTrayValidation(t *testing.T) {
	tooMany := make([]TrayEntry, maxTrayEntries+1)
	for i := range tooMany {
		tooMany[i] = TrayEntry{Label: "x", Feature: "f" + string(rune('a'+i))}
	}
	if err := validateTrayEntries(tooMany); err == nil {
		t.Fatal("超限必须拒")
	}
	cases := [][]TrayEntry{
		{{Label: "  ", Feature: "f"}},                  // 空名
		{{Label: "x", Feature: "f", Path: `C:\a.exe`}}, // 双持
		{{Label: "x"}},                   // 两者皆空
		{{Label: "x", Path: `C:\a.txt`}}, // 非 exe
		{{Label: "a", Feature: "f"}, {Label: "b", Feature: "f"}},         // 重复
		{{Label: "a", Path: `C:\A.exe`}, {Label: "b", Path: `c:\a.EXE`}}, // 路径大小写归一后重复
	}
	for i, c := range cases {
		if err := validateTrayEntries(c); err == nil {
			t.Fatalf("违例 %d 没被拒", i)
		}
	}
}

// 回归：删除托盘条目曾当场越界 panic（遍历中就地缩短切片，windowsgui 下
// 表现为"点删除程序直接消失"）。删除必须挪到本帧遍历结束后执行。
func TestTrayEntryDeleteSurvivesFrame(t *testing.T) {
	root := t.TempDir()
	seed := []TrayEntry{
		{Label: "AirSnip", Feature: "airsnip"},
		{Label: "测网速", Feature: "speedtest"},
		{Label: "notepad", Path: `C:\Windows\System32\notepad.exe`},
	}
	if err := SaveTrayEntries(root, seed); err != nil {
		t.Fatal(err)
	}
	p := NewSettings(root)
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "托盘菜单")
	// 三行都在，删第一行（若就地删，本帧下一行越界 panic，测试进程当场崩）。
	for _, want := range []string{"AirSnip", "测网速", "notepad"} {
		if lineWith(t, d, want) == "" {
			t.Fatalf("屏面上没有条目 %q", want)
		}
	}
	clickNode(t, d, gfx.RoleButton, "删除")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTrayEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Feature != "speedtest" || got[1].Path != seed[2].Path {
		t.Fatalf("删除后清单失真：%+v", got)
	}
	// 删剩最后一行也要活（末位删除此前不崩，一并钉住）。
	clickNode(t, d, gfx.RoleButton, "删除")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	clickNode(t, d, gfx.RoleButton, "删除")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadTrayEntries(root); err != nil || len(got) != 0 {
		t.Fatalf("全删后应为空：%+v %v", got, err)
	}
}

// 清空后必须能一键恢复默认（播种只认文件缺失，界面上没有这条路就死了）。
func TestTrayResetToDefaults(t *testing.T) {
	root := t.TempDir()
	if err := SaveTrayEntries(root, []TrayEntry{{Label: "only", Feature: spec.FeatureSysInfo}}); err != nil {
		t.Fatal(err)
	}
	p := NewSettings(root)
	d := openSettings(t, p)
	clickNode(t, d, gfx.RoleButton, "托盘菜单")
	clickNode(t, d, gfx.RoleButton, "恢复默认")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTrayEntries(root)
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultTrayEntries()
	if len(got) != len(want) {
		t.Fatalf("恢复默认应 %d 项，得 %d：%+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i].Feature != want[i].Feature {
			t.Fatalf("第 %d 项：%+v ≠ %+v", i+1, got[i], want[i])
		}
	}
}

func TestTrayAppIconsRemainVisibleAndClickable(t *testing.T) {
	root := t.TempDir()
	if err := SaveTrayEntries(root, []TrayEntry{
		{Feature: "speedtest", Label: "测网速"},
		{Path: filepath.Join(root, "notepad.exe"), Label: "记事本"},
	}); err != nil {
		t.Fatal(err)
	}
	p := NewSettings(root)
	choices := []TrayChoice{{ID: "speedtest", Label: "测网速"}, {ID: "quickwheel", Label: "快捷轮盘"}, {ID: "airsnip", Label: "AirSnip"}}
	p.TrayCatalog = func() []TrayChoice { return choices }
	page := ui.NewPage(ui.PageConfig{View: p.Page})
	session, err := headless.Open(ui.Configure(page, app.Config{Width: 640, Height: 720}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	d := session.Driver()
	clickNode(t, d, gfx.RoleButton, "托盘菜单")
	clickNode(t, d, gfx.RoleButton, "添加应用或系统工具")
	if _, ok := nodeWith(t, d, gfx.RoleButton, "测网速"); ok {
		t.Fatal("已添加的应用不应再出现在选择器里")
	}
	frame := visualFrame(t, d)
	assertSavedLogo := func(frame app.Snapshot, ch TrayChoice) {
		t.Helper()
		name := visualLabel(t, frame, ch.Label)
		artwork, _ := LogoPixels(ch.ID)
		for _, image := range frame.Labels {
			if image.BitmapID == artwork.ID && image.BitmapWidth > 0 &&
				image.Bounds.X+image.Bounds.Width <= name.Bounds.X &&
				name.Bounds.Y+name.Bounds.Height/2 >= image.Bounds.Y &&
				name.Bounds.Y+name.Bounds.Height/2 < image.Bounds.Y+image.Bounds.Height &&
				(!image.Clipped || within(image.Clip, image.Bounds)) {
				return
			}
		}
		t.Fatalf("已添加的 %s 没有在名称左侧完整显示图标", ch.Label)
	}
	assertSavedLogo(frame, choices[0])
	if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
		if err := session.Screenshot(filepath.Join(dir, "gx-tray-picker.png")); err != nil {
			t.Fatal(err)
		}
	}
	var icon gfx.Rect
	for _, ch := range choices[1:] {
		button := visualHit(t, frame, gfx.RoleButton, ch.Label)
		name := visualLabel(t, frame, ch.Label)
		artwork, _ := LogoPixels(ch.ID)
		icon = gfx.Rect{}
		for _, image := range frame.Labels {
			if image.BitmapID != artwork.ID || image.BitmapWidth == 0 {
				continue
			}
			if within(button.Bounds, image.Bounds) && image.Bounds.X+image.Bounds.Width <= name.Bounds.X &&
				(!image.Clipped || within(image.Clip, image.Bounds)) {
				icon = image.Bounds
				break
			}
		}
		if icon.Width == 0 {
			t.Fatalf("%s 的应用图标没有完整显示在名称左侧", ch.Label)
		}
	}
	if err := d.Click(icon.X+icon.Width/2, icon.Y+icon.Height/2); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTrayEntries(root)
	if err != nil || len(got) != 3 || got[2].Feature != "airsnip" {
		t.Fatalf("点击 AirSnip 图标未将它加入托盘菜单：%+v, %v", got, err)
	}
	assertSavedLogo(visualFrame(t, d), choices[2])
}
