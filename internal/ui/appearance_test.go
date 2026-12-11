package ui

import (
	"math"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/ledger"
)

// colorLuminance 是 WCAG 的相对亮度；gfx 没有现成的，读屏面的对比度只能自己算。
func colorLuminance(c gfx.Color) float64 {
	lin := func(s float32) float64 {
		if s <= 0.04045 {
			return float64(s) / 12.92
		}
		return math.Pow((float64(s)+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.Red) + 0.7152*lin(c.Green) + 0.0722*lin(c.Blue)
}

// wcagContrast 是两种颜色的对比度比值（≥4.5 才算正文可读）。
func wcagContrast(a, b gfx.Color) float64 {
	la, lb := colorLuminance(a), colorLuminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func TestAppearanceRestartAndNativeText(t *testing.T) {
	root := t.TempDir()
	p := ledger.DefaultPrefs()
	p.Theme, p.Accent, p.Font = "dark", "iris", "songti"
	if err := p.Write(root); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.ReadPrefs(root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewShell()
	defer s.CloseAppearance()
	if err := s.ApplyAppearance(reopened); err != nil {
		t.Fatal(err)
	}
	if s.font != "songti" {
		t.Fatalf("重启后字体键没恢复：want songti，got %q", s.font)
	}
	if got := s.Palette().Primary; got != gfx.RGB24(0xbba9fa) {
		t.Fatalf("重启后色板没恢复深色鸢尾：%v", got)
	}
	reopened.Theme, reopened.Font = "light", "plain"
	if err := s.ApplyAppearance(reopened); err != nil {
		t.Fatal(err)
	}
	if got := s.Palette().Primary; got != gfx.RGB24(0x6741ca) {
		t.Fatalf("切换浅色后仍使用旧色板：%v", got)
	}
}

// TestAppearanceFontFallsBackToSystem 钉住"能拿到就用、拿不到回退系统默认"：
// 本机装了 Consolas 界面就走等宽（W 与 i 同宽），没装就画系统比例字体（不同宽）。
func TestAppearanceFontFallsBackToSystem(t *testing.T) {
	s := NewShell()
	t.Cleanup(s.CloseAppearance)
	engine := app.PlatformTextEngine()
	wide := func() float32 { return engine.Width("WWWWWWWW", 18, 400) }
	narrow := func() float32 { return engine.Width("iiiiiiii", 18, 400) }
	if err := s.ApplyAppearance(&ledger.Prefs{Theme: "light", Accent: "teal", Font: "plain"}); err != nil {
		t.Fatal(err)
	}
	installed := fontFamily("consolas") != ""
	t.Logf("本机可解析出的等宽族：%v", installed)
	if err := s.ApplyAppearance(&ledger.Prefs{Theme: "light", Accent: "teal", Font: "consolas"}); err != nil {
		t.Fatal(err)
	}
	if mono := wide() == narrow(); mono != installed {
		t.Fatalf("Consolas 可用=%v，界面却按等宽画=%v", installed, mono)
	}
	// 随附等宽字体（"mono"）已删：老配置落回系统默认，既不报错也不留残留族名。
	if err := s.ApplyAppearance(&ledger.Prefs{Theme: "light", Accent: "teal", Font: "mono"}); err != nil {
		t.Fatal(err)
	}
	if s.font != "plain" || wide() == narrow() {
		t.Fatalf("已删除的字体键没落回系统默认：font=%q", s.font)
	}
}

// TestAppearanceKeysSurvivePrefs 把两张表的键与账本对齐：
// 界面列出来的每个键都必须写得进、读得回（否则选了等于没选），野值一律落回默认。
func TestAppearanceKeysSurvivePrefs(t *testing.T) {
	root := t.TempDir()
	for _, f := range fontOptions {
		p := ledger.DefaultPrefs()
		p.Font = f.key
		if err := p.Write(root); err != nil {
			t.Fatal(err)
		}
		got, err := ledger.ReadPrefs(root)
		if err != nil || got.Font != f.key {
			t.Fatalf("字体键 %q 落盘再读回是 %q（%v）", f.key, got.Font, err)
		}
	}
	for _, a := range accents {
		p := ledger.DefaultPrefs()
		p.Accent = a.key
		if err := p.Write(root); err != nil {
			t.Fatal(err)
		}
		got, err := ledger.ReadPrefs(root)
		if err != nil || got.Accent != a.key {
			t.Fatalf("色板键 %q 落盘再读回是 %q（%v）", a.key, got.Accent, err)
		}
	}
	for _, wild := range [...]struct{ field, value string }{{"font", "mono"}, {"accent", "neon"}} {
		p := ledger.DefaultPrefs()
		switch wild.field {
		case "font":
			p.Font = wild.value
		case "accent":
			p.Accent = wild.value
		}
		if err := p.Write(root); err != nil {
			t.Fatal(err)
		}
		got, err := ledger.ReadPrefs(root)
		if err != nil {
			t.Fatal(err)
		}
		if (wild.field == "font" && got.Font != "plain") || (wild.field == "accent" && got.Accent != "teal") {
			t.Fatalf("野值 %s=%q 没落回默认：%+v", wild.field, wild.value, got)
		}
	}
}

// TestAccentSurfacesUnified 是机主要求的三条口径：侧栏与页面同色、渐变淡到不刺眼、
// 每块底上的文字（含渐变最深处）两档都得读得动。
func TestAccentSurfacesUnified(t *testing.T) {
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		for _, a := range accents {
			t.Run(a.key+"/"+mode.String(), func(t *testing.T) {
				s := NewShell()
				s.accent = a.key
				s.SetThemeChoice(mode)
				pal := s.Palette()
				tk := tokensFor(pal)
				if tk.Sidebar != tk.Surface {
					t.Errorf("侧栏与页面底色有色差：sidebar=%v surface=%v", tk.Sidebar, tk.Surface)
				}
				if ratio := wcagContrast(tk.Surface, tk.SurfaceDeep); ratio >= 1.4 {
					t.Errorf("背景渐变太浓（%.2f:1），不是淡雅一层", ratio)
				}
				for _, pair := range [...]struct {
					ink, bg  gfx.Color
					name     string
					minRatio float64
				}{
					{tk.RowText, tk.Surface, "行文字/页面底", 4.5},
					{tk.RowText, tk.RowHover, "行文字/悬停底", 4.5},
					{tk.RowText, tk.RowSelected, "行文字/选中底", 4.5},
					{tk.RowText, tk.SurfaceDeep, "行文字/渐变深处", 4.5},
					{tk.TextMuted, tk.Surface, "次要文字/页面底", 4.5},
					{tk.TextMuted, tk.RowHover, "次要文字/悬停底", 4.5},
					{tk.TextMuted, tk.RowSelected, "次要文字/选中底", 4.5},
					{tk.TextMuted, tk.SurfaceDeep, "次要文字/渐变深处", 4.5},
					{pal.PrimaryForeground, pal.Primary, "主按钮文字", 4.5},
				} {
					if r := wcagContrast(pair.ink, pair.bg); r < pair.minRatio {
						t.Errorf("%s 对比度 %.2f:1，低于 4.5:1", pair.name, r)
					}
				}
			})
		}
	}
}

func TestAppearanceRadioChoicesPersist(t *testing.T) {
	root := t.TempDir()
	p := NewSettings(root)
	page := ui.NewPage(ui.PageConfig{View: func(c ui.C) {
		ui.Column(c).FillWidth().Children(func() { p.appearanceSettings(c) })
	}})
	d, err := app.NewDriver(ui.Configure(page, app.Config{Width: 720, Height: 720}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	clickNode(t, d, gfx.RoleRadio, "朱砂")
	clickNode(t, d, gfx.RoleRadio, "宋体")
	got, err := ledger.ReadPrefs(root)
	if err != nil || got.Accent != "cinnabar" || got.Font != "songti" {
		t.Fatalf("选择未保存：%+v，%v", got, err)
	}
}
