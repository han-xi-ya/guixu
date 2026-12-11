package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/ledger"
)

type colors struct {
	primary, onPrimary, page, panel, soft, hover, selected, text, mutedText, border uint32
	// chromeHover 是侧栏行的悬停底；cardBorder 是卡片描边一档。
	//
	// 侧栏**面**没有独立档位：它与页面底同色（applyAccent 落 activeChrome = page），
	// 机主要求两块皮不许有色差，"这是一条栏"由行的悬停/选中态说。
	chromeHover, cardBorder uint32
}

var accents = [...]struct {
	key, label  string
	light, dark colors
}{
	{"teal", "青壳", colors{0x0d8284, 0xffffff, 0xf3f7f8, 0xffffff, 0xf7fafb, 0xeef5f5, 0xe2f1f0, 0x14252c, 0x667980, 0xc7d6d9, 0xe2ecee, 0xdce6e8}, colors{0x42b7b4, 0x052326, 0x071318, 0x0e1c22, 0x12252c, 0x173039, 0x1a3d44, 0xe8f2f3, 0x9aadb2, 0x31505a, 0x202c30, 0x213840}},
	{"sky", "碧空", colors{0x0064b5, 0xffffff, 0xf1f5fa, 0xffffff, 0xf6f8fb, 0xe7edf5, 0xc7dcf8, 0x192029, 0x5e6a79, 0xb8c2ce, 0xd8e1e8, 0xdae0e8}, colors{0x4ebdf7, 0x00243e, 0x151a20, 0x1f252c, 0x2a3139, 0x373f4a, 0x2f4c74, 0xedf0f6, 0xadb5c0, 0x525f6f, 0x2d3338, 0x38404b}},
	{"iris", "鸢尾", colors{0x6741ca, 0xffffff, 0xf4f2f9, 0xffffff, 0xf9f7fd, 0xede9f5, 0xded2f6, 0x211d29, 0x6c657b, 0xc0bace, 0xddd8e9, 0xdfdce7}, colors{0xbba9fa, 0x27124b, 0x1a1620, 0x25212e, 0x312c3a, 0x3f3a4b, 0x4e3e6a, 0xf1eff5, 0xb6b2bf, 0x5f5770, 0x332f39, 0x413b4c}},
	{"jade", "青瓷", colors{0x006869, 0xffffff, 0xeef6f6, 0xffffff, 0xf3f9f9, 0xe3eeee, 0xbae3e2, 0x142222, 0x506363, 0xb1c4c3, 0xd8e1e2, 0xd6e2e1}, colors{0x5dd1cf, 0x002525, 0x0f1b1b, 0x192626, 0x233232, 0x2e4140, 0x005758, 0xeaf2f2, 0xb3c1c1, 0x476261, 0x283434, 0x2f4242}},
	{"onyx", "曜石", colors{0x0649b8, 0xffffff, 0xf2f7fc, 0xffffff, 0xeef2f6, 0xdfe7ef, 0xcfe0f2, 0x0a0f14, 0x333c46, 0x455263, 0xccd6e4, 0x838f9d}, colors{0x79b7ff, 0x04223f, 0x05070a, 0x0d1117, 0x141a22, 0x1c2530, 0x244268, 0xf2f6fb, 0xb9c4d0, 0x78818c, 0x1e2125, 0x5c646f}},
	{"cinnabar", "朱砂", colors{0xa62a3c, 0xffffff, 0xfaf4f3, 0xffffff, 0xfaf1f0, 0xf7e8e6, 0xf5dedb, 0x2b1d1e, 0x7d6a69, 0xdccac7, 0xf2e3e1, 0xe8d8d6}, colors{0xff8b93, 0x3e0b12, 0x150f10, 0x1e1617, 0x291f20, 0x342627, 0x4a2b2e, 0xf6ecea, 0xb5a1a0, 0x54383a, 0x3a2a2b, 0x3d2c2e}},
	{"amber", "琥珀", colors{0x8f5600, 0xffffff, 0xfaf6ef, 0xffffff, 0xfaf3e8, 0xf6ead6, 0xf3e2c7, 0x2a2114, 0x77684f, 0xdccdb4, 0xf2e6d2, 0xe9dcc7}, colors{0xf0b35c, 0x3a2400, 0x17130c, 0x211b12, 0x2b2317, 0x372c1c, 0x4d3a1d, 0xf5eddf, 0xb8a888, 0x5a4526, 0x3b2f1f, 0x413424}},
	{"slate", "石墨", colors{0x33414f, 0xffffff, 0xf4f6f7, 0xffffff, 0xf6f8f9, 0xe9edf1, 0xdde4ea, 0x171d23, 0x616c78, 0xc6ced6, 0xe4e9ee, 0xdde2e7}, colors{0x9fb3c8, 0x101a24, 0x101315, 0x191d21, 0x22272c, 0x2b3238, 0x3b444d, 0xeef1f4, 0xa8b2bc, 0x4a545e, 0x31383f, 0x343b42}},
}

// activeChrome/activeChromeHover 是当前色板的侧栏面与其行悬停；
// activeSurfaceDeep 是背景渐变的下端（主色极淡一层压在页面底上）。
// Theme 没有这三个语义槽，applyAccent 每次落色板时同步在此单源，tokensFor 现取。
var activeChrome, activeChromeHover, activeSurfaceDeep gfx.Color

// surfaceTintLight/surfaceTintDark 是渐变下端里主色的占比：浅档淡一点，
// 深档再浓些才看得出来，两头都远在"花哨"以下（对比度由 appearance_test 兜）。
const (
	surfaceTintLight = 0.07
	surfaceTintDark  = 0.10
)

func applyAccent(t *ui.Theme, key string, dark bool) {
	a := &accents[0]
	for i := range accents {
		if accents[i].key == key {
			a = &accents[i]
			break
		}
	}
	v := a.light
	if dark {
		v = a.dark
	}
	rgb := gfx.RGB24
	t.Primary, t.PrimaryForeground = rgb(v.primary), rgb(v.onPrimary)
	t.Background, t.Card, t.CardElevated = rgb(v.page), rgb(v.panel), rgb(v.panel)
	t.Foreground, t.MutedForeground = rgb(v.text), rgb(v.mutedText)
	t.Muted, t.Hover, t.Accent = rgb(v.soft), rgb(v.hover), rgb(v.selected)
	t.Ring = t.Primary
	t.Border = rgb(v.cardBorder)
	t.Input, t.CardForeground = rgb(v.border), t.Foreground
	t.Popover, t.PopoverForeground = t.CardElevated, t.Foreground
	t.Secondary, t.SecondaryForeground = t.Muted, t.Foreground
	t.AccentForeground = t.Foreground
	t.Selection, t.SelectionForeground = t.Accent, t.Foreground
	// 侧栏面 = 页面底（色差红线），渐变由 tokensFor 把 activeSurfaceDeep 叠上去。
	activeChrome, activeChromeHover = rgb(v.page), rgb(v.chromeHover)
	tint := float32(surfaceTintLight)
	if dark {
		tint = float32(surfaceTintDark)
	}
	activeSurfaceDeep = rgb(v.primary).WithAlpha(tint).Over(rgb(v.page))
}

// fontOptions 是「界面字体」的全部选项：key 落盘，label 给人看，family 是系统自带的
// 字体族名（DirectWrite 的家族名，不是 GDI 那种带样式的写法）。
//
// 归墟不再随附字体文件：选项一律取 Windows 自带的族，本机没有就回退系统默认界面字体。
var fontOptions = [...]struct{ key, label, family string }{
	{"plain", "系统默认", ""},
	{"yahei", "微软雅黑", "Microsoft YaHei"},
	{"segoe", "Segoe UI", "Segoe UI"},
	{"dengxian", "等线", "DengXian"},
	{"songti", "宋体", "SimSun"},
	{"heiti", "黑体", "SimHei"},
	{"consolas", "等宽 Consolas", "Consolas"},
}

// systemFamilies 列一次本机字体族名就用一辈子：枚举要几十毫秒，只在换字体时取，
// 绝不进绘制路径。键是小写族名。
var systemFamilies = sync.OnceValue(func() map[string]bool {
	set := make(map[string]bool, 64)
	for _, name := range app.FontFamilies() {
		set[strings.ToLower(strings.TrimSpace(name))] = true
	}
	return set
})

// hasFontFamily 报告本机装了没有这一族。平台列不出表时按"装了"办：
// Viva 对没命中的族名本来就画系统字体，回退落在引擎那一侧，不会画出空白。
func hasFontFamily(family string) bool {
	set := systemFamilies()
	return len(set) == 0 || set[strings.ToLower(family)]
}

// fontFamily 把偏好键翻成交给 Viva 的族名（空串 = 系统默认界面字体）；
// 野键与本机没有的族一样回空串，"能拿到就用、拿不到回退"只有这一处口径。
func fontFamily(key string) string {
	for _, f := range fontOptions {
		if f.key == key && f.family != "" && hasFontFamily(f.family) {
			return f.family
		}
	}
	return ""
}

// isFontKey 报告键在选项表里（老配置留下的 "mono" 已随字体文件一起删掉）。
func isFontKey(key string) bool {
	for _, f := range fontOptions {
		if f.key == key {
			return true
		}
	}
	return false
}

// ApplyAppearance applies the three preferences to the shell and Viva's text engine.
func (s *Shell) ApplyAppearance(p *ledger.Prefs) error {
	mode, _ := ParseThemeMode(ledger.NormalizeTheme(p.Theme))
	s.SetThemeChoice(mode)
	native := app.AppearanceUnknown
	switch mode {
	case ThemeLight:
		native = app.AppearanceLight
	case ThemeDark:
		native = app.AppearanceDark
	}
	app.SetNativeAppearance(native)
	s.accent = p.Accent
	key := p.Font
	if !isFontKey(key) {
		key = "plain" // 随附等宽字体已删：老配置里的 "mono" 与任何野值一样落回系统默认
	}
	if s.font == key {
		return nil
	}
	if !app.SetInterfaceFontFamily(fontFamily(key)) {
		return fmt.Errorf("当前平台不支持设置界面字体")
	}
	s.font = key
	return nil
}

// CloseAppearance releases process-private font resources on application exit.
func (s *Shell) CloseAppearance() {
	if s.font != "" {
		app.SetInterfaceFontFamily("")
		s.font = ""
	}
}

func (p *SettingsPanel) appearanceSettings(c ui.C) {
	p.themeSection(c)
	beforeAccent, beforeFont := p.Prefs.Accent, p.Prefs.Font
	ui.Text(c, "色板").Bold()
	ui.Flow(c.Key("accent")).FillWidth().Gap(space8).FocusGroup(ui.FocusBoth).Children(func() {
		for _, a := range accents {
			b := ui.RadioBase(c.Key(a.key), &p.Prefs.Accent, a.key, a.label)
			if b.State().FocusVisible {
				p.Prefs.Accent = a.key
			}
			if p.Prefs.Accent == a.key {
				b.Background(c.Theme().Accent)
			}
			b.Height(inputHeight).PadX(space8).Radius(radius6).Items(ui.Center).Gap(space4).
				Focus(ui.Look{}.Ring(c.Theme().Metrics.FocusRing(), c.Theme().Ring)).Children(func() {
				ui.Row(c).Width(12).Height(12).Radius(6).Background(gfx.RGB24(a.light.primary))
				label := ui.Text(c, a.label)
				if p.Prefs.Accent == a.key {
					label.Bold().Color(c.Theme().Primary)
				}
			})
		}
	})
	ui.Text(c, "界面字体").Bold()
	ui.Flow(c.Key("font")).FillWidth().Gap(space8).FocusGroup(ui.FocusBoth).Children(func() {
		for _, f := range fontOptions {
			ui.Radio(c.Key(f.key), &p.Prefs.Font, f.key, f.label)
		}
	})
	switch family := fontFamily(p.Prefs.Font); {
	case p.Prefs.Font == "" || p.Prefs.Font == "plain":
		ui.Wrap(c, "使用系统界面字体，不随附大体积字体文件。").Muted()
	case family != "":
		ui.Wrap(c, "界面文字用 "+family+"（系统自带字体，不随附字体文件），缺字由系统补齐。").Muted()
	default:
		ui.Wrap(c, "本机没装这一族，已回退系统默认界面字体。").Muted()
	}
	if beforeAccent != p.Prefs.Accent || beforeFont != p.Prefs.Font {
		p.record()
		p.savedFor = "appearance"
	}
	if p.savedFor == "appearance" {
		ui.Wrap(c, p.saved)
	}
}
