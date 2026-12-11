package hotkey

import (
	"errors"
	"testing"
)

// 组合键的规范化与合法性判据。
//
// 规范化做得对不对，决定冲突检测会不会漏 ——
// 判据写成"两种写法必须是同一个组合"，而不是"某个字符串等于某个字符串"。

func TestParseValidCombos(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantMod Mods
		wantKey string
	}{
		{"Ctrl+K", "Ctrl+K", ModCtrl, "K"},
		{"ctrl+k", "Ctrl+K", ModCtrl, "K"},
		{"CTRL+K", "Ctrl+K", ModCtrl, "K"},
		{"Shift+Ctrl+K", "Ctrl+Shift+K", ModCtrl | ModShift, "K"},
		{"ctrl+shift+k", "Ctrl+Shift+K", ModCtrl | ModShift, "K"},
		{"Control+Alt+Shift+Win+Z", "Ctrl+Alt+Shift+Win+Z", ModCtrl | ModAlt | ModShift | ModWin, "Z"},
		{"Ctrl+1", "Ctrl+1", ModCtrl, "1"},
		{"Ctrl+F3", "Ctrl+F3", ModCtrl, "F3"},
	}

	for _, tc := range cases {
		got, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", tc.in, err)
		}
		if got.String() != tc.want {
			t.Errorf("解析 %q = %q, 期望 %q", tc.in, got.String(), tc.want)
		}
		if got.Mods != tc.wantMod {
			t.Errorf("解析 %q 的修饰键 = %d, 期望 %d", tc.in, got.Mods, tc.wantMod)
		}
		if got.Key != tc.wantKey {
			t.Errorf("解析 %q 的主键 = %q, 期望 %q", tc.in, got.Key, tc.wantKey)
		}
	}
}

// 修饰键别名各自归到正确的位。
func TestParseModifierAliases(t *testing.T) {
	cases := []struct {
		in      string
		wantMod Mods
		wantStr string
	}{
		{"ctrl+a", ModCtrl, "Ctrl+A"},
		{"control+a", ModCtrl, "Ctrl+A"},
		{"alt+a", ModAlt, "Alt+A"},
		{"opt+a", ModAlt, "Alt+A"},
		{"option+a", ModAlt, "Alt+A"},
		{"shift+a", ModShift, "Shift+A"},
		{"win+a", ModWin, "Win+A"},
		{"windows+a", ModWin, "Win+A"},
		{"super+a", ModWin, "Win+A"},
		{"meta+a", ModWin, "Win+A"},
		{"cmd+a", ModWin, "Win+A"},
		{"ctrl+alt+shift+win+a", ModCtrl | ModAlt | ModShift | ModWin, "Ctrl+Alt+Shift+Win+A"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", tc.in, err)
		}
		if got.Mods != tc.wantMod {
			t.Errorf("解析 %q 的修饰键 = %d, 期望 %d", tc.in, got.Mods, tc.wantMod)
		}
		if got.String() != tc.wantStr {
			t.Errorf("解析 %q = %q, 期望 %q", tc.in, got.String(), tc.wantStr)
		}
	}
}

// 主键别名归到规范写法。
func TestParseKeyAliases(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ctrl+esc", "Ctrl+Esc"},
		{"ctrl+escape", "Ctrl+Esc"},
		{"ctrl+space", "Ctrl+Space"},
		{"ctrl+spacebar", "Ctrl+Space"},
		{"ctrl+enter", "Ctrl+Enter"},
		{"ctrl+return", "Ctrl+Enter"},
		{"ctrl+del", "Ctrl+Delete"},
		{"ctrl+backspace", "Ctrl+Backspace"},
		{"ctrl+tab", "Ctrl+Tab"},
		{"ctrl+f1", "Ctrl+F1"},
		{"ctrl+f24", "Ctrl+F24"},
		{"ctrl+pageup", "Ctrl+PageUp"},
		{"ctrl+pagedown", "Ctrl+PageDown"},
		{"ctrl+printscreen", "Ctrl+PrintScreen"},
		{"ctrl+up", "Ctrl+Up"},
		{"ctrl+down", "Ctrl+Down"},
		{"ctrl+left", "Ctrl+Left"},
		{"ctrl+right", "Ctrl+Right"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", tc.in, err)
		}
		if got.String() != tc.want {
			t.Errorf("解析 %q = %q, 期望 %q", tc.in, got.String(), tc.want)
		}
	}
}

// 标点可以作主键。
func TestParsePunctuationKey(t *testing.T) {
	got, err := Parse("ctrl+;")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got.Key != ";" {
		t.Errorf("主键 = %q, 期望 %q", got.Key, ";")
	}
}

// 非法组合一律报 ErrInvalidCombo。
func TestParseInvalidCombos(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"K",
		"F5",
		"5",
		"Ctrl",
		"Ctrl+Shift",
		"Ctrl++Shift",
		"+",
		"Ctrl+",
		"Ctrl+A+B",
		"Ctrl+NoSuchKey",
		"Ctrl+F25",
	}
	for _, in := range cases {
		if _, err := Parse(in); err == nil {
			t.Errorf("非法组合 %q 被放行了", in)
		} else if !errors.Is(err, ErrInvalidCombo) {
			t.Errorf("解析 %q 的错误类型不对: %v", in, err)
		}
	}
}

// 同一个组合的两种写法，解析结果必须**完全相等**（能当 map 键用）。
func TestEquivalentSpellingsParseEqual(t *testing.T) {
	groups := [][]string{
		{"Ctrl+Shift+V", "ctrl+shift+v", "SHIFT+CTRL+v", "Control+shift+v"},
		{"Alt+F4", "alt+f4", "OPT+f4"},
		{"Win+Space", "cmd+space", "super+spacebar"},
	}
	for _, g := range groups {
		first, err := Parse(g[0])
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", g[0], err)
		}
		for _, s := range g[1:] {
			got, err := Parse(s)
			if err != nil {
				t.Fatalf("解析 %q 失败: %v", s, err)
			}
			if got != first {
				t.Errorf("%q 与 %q 应是同一个组合, 实际 %v vs %v", g[0], s, got, first)
			}
		}
	}
}

// HasMod 报告修饰键。
func TestHasMod(t *testing.T) {
	c, err := Parse("ctrl+shift+k")
	if err != nil {
		t.Fatal(err)
	}
	if !c.HasMod(ModCtrl) || !c.HasMod(ModShift) {
		t.Error("HasMod 报错了")
	}
	if c.HasMod(ModAlt) || c.HasMod(ModWin) {
		t.Error("HasMod 误报了")
	}
}

// Normalize 出错时不返回半成品字符串。
func TestNormalizeError(t *testing.T) {
	got, err := Normalize("K")
	if err == nil {
		t.Fatal("应报错")
	}
	if got != "" {
		t.Errorf("出错时不该返回字符串, 实际 %q", got)
	}
}
