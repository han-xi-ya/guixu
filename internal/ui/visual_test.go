package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/ledger"
)

func visualDriver(t *testing.T, shell *Shell, body func(ui.C)) *app.Driver {
	t.Helper()
	palette := shell.Palette()
	page := ui.NewPage(ui.PageConfig{
		Theme: &palette,
		View:  func(c ui.C) { shell.Page(c, body) },
	})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Width: 640, Height: 440}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func visualFrame(t *testing.T, d *app.Driver) app.Snapshot {
	t.Helper()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	return d.Snapshot()
}

func visualHit(t *testing.T, frame app.Snapshot, role gfx.Role, label string) gfx.Hit {
	t.Helper()
	for _, hit := range frame.Hits {
		if hit.Role == role && hit.Label == label {
			return hit
		}
	}
	t.Fatalf("找不到 %v %q", role, label)
	return gfx.Hit{}
}

func visualLabel(t *testing.T, frame app.Snapshot, value string) app.Label {
	t.Helper()
	for _, label := range frame.Labels {
		if label.Value == value {
			return label
		}
	}
	t.Fatalf("找不到屏面文字 %q", value)
	return app.Label{}
}

func within(outer, inner gfx.Rect) bool {
	return inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.Width <= outer.X+outer.Width && inner.Y+inner.Height <= outer.Y+outer.Height
}

func testContrast(t *testing.T, frame app.Snapshot, label app.Label) {
	t.Helper()
	// Empty renderer labels have no glyphs (for example, image nodes).
	if label.Value == "" {
		return
	}
	// Read the painted surface directly beneath the middle of the label,
	// including tinted fills and nested surfaces. The midpoint is away
	// from the rounded corners of the controls exercised here.
	b := label.Bounds
	point := gfx.Rect{X: b.X + b.Width/2, Y: b.Y + b.Height/2}
	var background gfx.Color
	for _, p := range frame.Primitives {
		if p.Kind == app.RectanglePrimitive && p.Layer <= label.Layer && within(p.Bounds, point) &&
			(!p.Clipped || within(p.Clip, point)) {
			background = p.Color.Over(background)
		}
	}
	if background.Alpha != 1 {
		t.Fatalf("%q 没有绘制不透明的页面底色", label.Value)
	}
	luminance := func(c gfx.Color) float64 {
		linear := func(s float32) float64 {
			if s <= 0.04045 {
				return float64(s) / 12.92
			}
			return math.Pow((float64(s)+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(c.Red) + 0.7152*linear(c.Green) + 0.0722*linear(c.Blue)
	}
	a, bLum := luminance(label.Color.Over(background)), luminance(background)
	if ratio := (max(a, bLum) + 0.05) / (min(a, bLum) + 0.05); ratio < 4.5 {
		t.Errorf("%q 对比度 %.2f:1，低于 4.5:1", label.Value, ratio)
	}
}

func TestVersionTableNarrowVisual(t *testing.T) {
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		t.Run(mode.String(), func(t *testing.T) {
			shell := NewShell()
			shell.SetThemeChoice(mode)
			if err := shell.SetNav([]NavItem{}); err != nil {
				t.Fatal(err)
			}

			var installed string
			table := VersionTable{
				FetchedAt: "12:30",
				Rows: []VersionRow{{
					Version: "1.2.3", Tag: "v1.2.3", Pre: true,
					SizeText: "12 MiB", ArchText: "x64",
					Asset: "app-windows-x64.zip",
				}},
				OnInstall: func(version string) { installed = version },
			}
			d := visualDriver(t, shell, table.View)
			if err := d.Resize(504, 440); err != nil {
				t.Fatal(err)
			}
			narrow := visualFrame(t, d)
			workbench := visualHit(t, narrow, gfx.RoleButton, "工作台")
			install := visualHit(t, narrow, gfx.RoleButton, "安装")
			visualHit(t, narrow, gfx.RoleColumnHeader, "版本")
			visualHit(t, narrow, gfx.RoleColumnHeader, "操作")

			if workbench.Bounds.Height != 40 || install.Bounds.Height != 24 {
				t.Errorf("导航/行内控件高度 = %g/%g，期望 40/24", workbench.Bounds.Height, install.Bounds.Height)
			}
			var row gfx.Hit
			for _, h := range narrow.Hits {
				if h.Role == gfx.RoleColumnHeader && h.Label != "版本" && h.Label != "操作" {
					t.Errorf("窄表不该绘制 %q 列", h.Label)
				}
				if h.Role == gfx.RoleGroup && strings.Contains(h.Label, "v1.2.3") {
					row = h
				}
			}
			if row.Bounds.Height != 40 || !strings.Contains(row.Description, "x64") ||
				!strings.Contains(row.Description, "app-windows-x64.zip") ||
				!within(row.Bounds, install.Bounds) {
				t.Errorf("折叠行的高度、架构描述或操作区域有误：bounds=%+v description=%q install=%+v",
					row.Bounds, row.Description, install.Bounds)
			}

			viewport := gfx.Rect{Width: 504, Height: 440}
			for _, tc := range []struct {
				label string
				font  float32
			}{
				{"远程可用版本", 16}, {"版本", 12},
				{"v1.2.3", 11}, {"预发布", 11}, {"安装", 12},
			} {
				label := visualLabel(t, narrow, tc.label)
				if label.FontSize != tc.font {
					t.Errorf("%q 的字号 %g，期望 %g", label.Value, label.FontSize, tc.font)
				}
				if !within(viewport, label.Bounds) || label.Clipped && !within(label.Clip, label.Bounds) {
					t.Errorf("%q 被裁切：bounds=%+v clip=%+v", label.Value, label.Bounds, label.Clip)
				}
				testContrast(t, narrow, label)
			}

			if err := d.Click(install.Bounds.X+install.Bounds.Width/2, install.Bounds.Y+install.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			visualFrame(t, d)
			if installed != "1.2.3" {
				t.Fatalf("窄屏行内按钮点到的版本 = %q", installed)
			}

			if err := d.Resize(900, 440); err != nil {
				t.Fatal(err)
			}
			wide := visualFrame(t, d)
			visualHit(t, wide, gfx.RoleColumnHeader, "状态")
			visualLabel(t, wide, "12 MiB")
		})
	}
}

func TestVersionSelectionAndRunningOnDifferentRows(t *testing.T) {
	table := VersionTable{Rows: []VersionRow{
		{Version: "1.2", Installed: true, Active: true},
		{Version: "1.0", Installed: true, Running: true},
	}}
	d := visualDriver(t, NewShell(), table.View)
	for _, width := range []int{504, 640, 900} {
		if err := d.Resize(width, 440); err != nil {
			t.Fatal(err)
		}
		frame := visualFrame(t, d)
		hasStateColumn := false
		for _, h := range frame.Hits {
			if h.Role == gfx.RoleColumnHeader && h.Label == "状态" {
				hasStateColumn = true
			}
		}
		if hasStateColumn != (width >= 640) {
			t.Fatalf("%dpx：状态列可见性 %v", width, hasStateColumn)
		}
		for _, tc := range []struct{ version, want, absent string }{
			{"1.2", "当前选择", "运行中"}, {"1.0", "运行中", "当前选择"},
		} {
			label := visualLabel(t, frame, tc.want)
			var row gfx.Hit
			for _, h := range frame.Hits {
				if h.Role == gfx.RoleGroup && strings.HasPrefix(h.Label, "版本 "+tc.version+" · ") {
					row = h
					break
				}
			}
			if !strings.Contains(row.Label, tc.want) || strings.Contains(row.Label, tc.absent) ||
				!within(row.Bounds, label.Bounds) || label.Clipped && !within(label.Clip, label.Bounds) {
				t.Errorf("%dpx：%s 标签与行不符或被裁切：%q", width, tc.want, row.Label)
			}
		}
	}
}

func TestVersionTableLoadingVisual(t *testing.T) {
	table := VersionTable{Loading: true, FetchErr: "上次请求超时"}
	d := visualDriver(t, NewShell(), table.View)
	assertLoading := func() {
		t.Helper()
		frame := visualFrame(t, d)
		visualLabel(t, frame, "正在获取版本…")
		for _, label := range frame.Labels {
			if strings.Contains(label.Value, "远端不可达") || strings.Contains(label.Value, table.FetchErr) {
				t.Errorf("重取中仍绘制了上一次的错误：%q", label.Value)
			}
		}
	}
	assertLoading()

	table.Rows = []VersionRow{{Tag: "v2.0.0", Version: "2.0.0"}}
	assertLoading()
	visualLabel(t, d.Snapshot(), "v2.0.0")

	table.Loading = false
	frame := visualFrame(t, d)
	visualLabel(t, frame, "远端不可达："+table.FetchErr)
	visualLabel(t, frame, "v2.0.0")
	for _, label := range frame.Labels {
		if label.Value == "正在获取版本…" {
			t.Error("取数已结束但屏面仍显示加载中")
		}
	}
}

func TestSettingsNarrowVisual(t *testing.T) {
	shell := NewShell()
	shell.GoTo(PageSettings)
	shell.SetThemeChoice(ThemeLight)
	if err := shell.SetNav([]NavItem{}); err != nil {
		t.Fatal(err)
	}
	d := visualDriver(t, shell, NewSettings(t.TempDir()).Page)
	frame := visualFrame(t, d)
	viewport := gfx.Rect{Width: 640, Height: 440}
	if !visualHit(t, frame, gfx.RoleButton, "设置").Selected {
		t.Fatal("设置导航未选中")
	}
	for _, value := range []string{"开机与退出", "开机自启", "关闭窗口"} {
		label := visualLabel(t, frame, value)
		if !within(viewport, label.Bounds) || label.Clipped && !within(label.Clip, label.Bounds) {
			t.Errorf("%q 被裁切：bounds=%+v clip=%+v", label.Value, label.Bounds, label.Clip)
		}
		testContrast(t, frame, label)
	}
}

func TestHostedScrollDoesNotCarryIntoSettings(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "rufus", "1.0", ledger.KindFetch, true)
	m := NewModel()
	if !m.Select("rufus") {
		t.Fatal("未登记 Rufus")
	}
	m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) {
		rows := make([]VersionRow, 37)
		for i := range rows {
			v := fmt.Sprintf("v1.%d", i)
			rows[i] = VersionRow{Version: v, Tag: v}
		}
		deliver(RemoteVersions{Rows: rows, FetchedAt: "12:30"})
	})
	shell := NewShell()
	settings := NewSettings(root)
	shell.GoTo(PageSettings)
	d := visualDriver(t, shell, func(c ui.C) {
		if shell.Current() == PageSettings {
			settings.Page(c)
		} else {
			m.Hosted(c)
		}
	})
	for _, size := range [][2]int{{640, 440}, {1024, 720}} {
		if err := d.Resize(size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		shell.GoTo(PageSettings)
		initial := visualLabel(t, visualFrame(t, d), "开机与退出").Bounds.Y
		shell.GoTo(PageHosted)
		before := visualFrame(t, d)
		if size[0] == 640 {
			h := visualHit(t, before, gfx.RoleButton, "版本管理").Bounds
			if err := d.Click(h.X+h.Width/2, h.Y+h.Height/2); err != nil {
				t.Fatal(err)
			}
			visualFrame(t, d)
		}
		wheel := gfx.ScrollEvent{X: float32(size[0] - 80), Y: float32(size[1] - 80), Precise: true}
		for _, step := range []struct {
			delta float32
			tag   string
		}{{10000, "v1.36"}, {-10000, "本地安装版本"}, {10000, "v1.36"}} {
			wheel.DeltaY = step.delta
			if err := d.Scroll(wheel); err != nil {
				t.Fatal(err)
			}
			frame := visualFrame(t, d)
			row := visualLabel(t, frame, step.tag)
			window := gfx.Rect{Width: float32(size[0]), Height: float32(size[1])}
			if !within(window, row.Bounds) || row.Clipped && !within(row.Clip, row.Bounds) {
				t.Fatalf("%v：滚动后 %s 不在表体视口：%+v clip=%+v", size, step.tag, row.Bounds, row.Clip)
			}
		}
		shell.GoTo(PageSettings)
		if got := visualLabel(t, visualFrame(t, d), "开机与退出").Bounds.Y; got != initial {
			t.Fatalf("设置页继承了托管页的滚动位置：got=%v want=%v", got, initial)
		}
	}
}
