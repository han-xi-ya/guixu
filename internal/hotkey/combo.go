package hotkey

import (
	"fmt"
	"strings"
)

// Mods 是修饰键集合（位掩码）。
//
// 位序固定 ⇒ 规范化字符串的修饰键顺序也固定（见 modOrder）。
type Mods uint8

const (
	// ModCtrl 是 Ctrl（Control）。
	ModCtrl Mods = 1 << iota
	// ModAlt 是 Alt（Option）。
	ModAlt
	// ModShift 是 Shift。
	ModShift
	// ModWin 是 Win（Super / Meta / Cmd）。
	ModWin
)

// modOrder 决定规范化字符串里的修饰键顺序。
//
// 顺序**必须固定**：否则 "Shift+Ctrl+K" 与 "Ctrl+Shift+K" 归一后仍是两个串，
// 冲突检测就会漏（这正是判据里盯着的那一条）。
var modOrder = []struct {
	mask Mods
	name string
}{
	{ModCtrl, "Ctrl"},
	{ModAlt, "Alt"},
	{ModShift, "Shift"},
	{ModWin, "Win"},
}

// Combo 是一个**规范化后**的组合键。
//
// 规范化 = 主键写法统一（大小写、别名）+ 修饰键顺序统一 ⇒ 两个 Combo 相等
// 当且仅当它们按规范写法是同一个组合。**冲突检测只认 Combo，不认原始字符串。**
type Combo struct {
	// Mods 是修饰键集合。
	Mods Mods `json:"mods"`
	// Key 是主键的规范写法，如 "K"、"F1"、"Space"、";"。
	Key string `json:"key"`
}

// String 返回规范写法，如 "Ctrl+Shift+K"。
func (c Combo) String() string {
	parts := make([]string, 0, 5)
	for _, mo := range modOrder {
		if c.Mods&mo.mask != 0 {
			parts = append(parts, mo.name)
		}
	}
	parts = append(parts, c.Key)
	return strings.Join(parts, "+")
}

// HasMod 报告该组合是否带某个修饰键。
func (c Combo) HasMod(m Mods) bool { return c.Mods&m != 0 }

// modAliases 是修饰键的别名表（小写 → 位掩码）。
//
// 别名多不是贪心：用户与配置文件里同一个修饰键有好几种写法，
// 认不全就会把同一个组合当成两个 ⇒ 冲突检测漏。
var modAliases = map[string]Mods{
	"ctrl":    ModCtrl,
	"control": ModCtrl,
	"alt":     ModAlt,
	"opt":     ModAlt,
	"option":  ModAlt,
	"shift":   ModShift,
	"win":     ModWin,
	"windows": ModWin,
	"super":   ModWin,
	"meta":    ModWin,
	"cmd":     ModWin,
}

// keyAliases 是主键的别名表（小写 → 规范写法）。
var keyAliases = map[string]string{
	"space":       "Space",
	"spacebar":    "Space",
	"enter":       "Enter",
	"return":      "Enter",
	"esc":         "Esc",
	"escape":      "Esc",
	"backspace":   "Backspace",
	"bksp":        "Backspace",
	"delete":      "Delete",
	"del":         "Delete",
	"insert":      "Insert",
	"ins":         "Insert",
	"tab":         "Tab",
	"home":        "Home",
	"end":         "End",
	"pageup":      "PageUp",
	"pgup":        "PageUp",
	"pagedown":    "PageDown",
	"pgdn":        "PageDown",
	"up":          "Up",
	"down":        "Down",
	"left":        "Left",
	"right":       "Right",
	"printscreen": "PrintScreen",
	"prtsc":       "PrintScreen",
	"print":       "PrintScreen",
	"numlock":     "NumLock",
	"capslock":    "CapsLock",
	"scrolllock":  "ScrollLock",
	"pause":       "Pause",
}

// init 补上 F1–F24（函数键有 24 个，手抄不值当 —— 写错一个就是一条假冲突）。
func init() {
	for i := 1; i <= 24; i++ {
		keyAliases[fmt.Sprintf("f%d", i)] = fmt.Sprintf("F%d", i)
	}
}

// punctuation 是可作主键的单个标点字符。
var punctuation = "`~!@#$%^&*()-_=+[]{}\\|;:'\",.<>/?"

// Parse 把任意写法的组合键解析成规范化形态。
//
// 认得：大小写任意（"ctrl+shift+k"）、修饰键别名（"control" / "opt" / "cmd"）、
// 主键别名（"esc" / "del" / "f3" / "space"）。
// 不认得：缺修饰键、只有修饰键没有主键、两个主键、空段、未知按键。
func Parse(raw string) (Combo, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Combo{}, fmt.Errorf("%w: 组合键为空", ErrInvalidCombo)
	}
	var (
		mods Mods
		key  string
	)
	for _, part := range strings.Split(s, "+") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			return Combo{}, fmt.Errorf("%w: 组合键 %q 里有空段（分隔符写多了？）", ErrInvalidCombo, raw)
		}
		low := strings.ToLower(tok)
		if m, ok := modAliases[low]; ok {
			mods |= m
			continue
		}
		if key != "" {
			return Combo{}, fmt.Errorf("%w: 组合键 %q 只能有一个主键", ErrInvalidCombo, raw)
		}
		k, err := canonicalKey(tok)
		if err != nil {
			return Combo{}, err
		}
		key = k
	}
	if mods == 0 {
		return Combo{}, fmt.Errorf("%w: 组合键 %q 至少要带一个修饰键（Ctrl/Alt/Shift/Win）", ErrInvalidCombo, raw)
	}
	if key == "" {
		return Combo{}, fmt.Errorf("%w: 组合键 %q 只有修饰键、没有主键", ErrInvalidCombo, raw)
	}
	return Combo{Mods: mods, Key: key}, nil
}

// Normalize 返回组合键的规范写法（供设置页与配置文件对齐用）。
func Normalize(raw string) (string, error) {
	c, err := Parse(raw)
	if err != nil {
		return "", err
	}
	return c.String(), nil
}

// canonicalKey 把一个主键 token 归一成规范写法。
func canonicalKey(tok string) (string, error) {
	runes := []rune(tok)
	if len(runes) == 1 {
		r := runes[0]
		switch {
		case r >= 'a' && r <= 'z':
			return strings.ToUpper(tok), nil
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return tok, nil
		case strings.ContainsRune(punctuation, r):
			return tok, nil
		}
		return "", fmt.Errorf("%w: 不认识的按键 %q", ErrInvalidCombo, tok)
	}
	if k, ok := keyAliases[strings.ToLower(tok)]; ok {
		return k, nil
	}
	return "", fmt.Errorf("%w: 不认识的按键 %q", ErrInvalidCombo, tok)
}
