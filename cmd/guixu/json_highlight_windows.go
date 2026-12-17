package main

import (
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
)

// jsonColors 是 JSON 高亮的一组 token 颜色，按明/暗主题各挑一套，
// 保证在编辑器底色上都能读。Start/End 是行内字节区间（见 components.CodeEditorRun）。
type jsonColors struct {
	key, str, num, lit, punct gfx.Color
}

// pickJSONColors 用背景亮度判明暗（Viva 无 IsDark 位）：暗底用亮色 token，亮底用深色 token。
func pickJSONColors(t gfx.Theme) jsonColors {
	lum := 0.299*t.Background.Red + 0.587*t.Background.Green + 0.114*t.Background.Blue
	if lum < 0.5 {
		return jsonColors{
			key:   gfx.RGB24(0xc4b5fd), // 淡紫
			str:   gfx.RGB24(0x86efac), // 淡绿
			num:   gfx.RGB24(0xfbbf24), // 琥珀
			lit:   gfx.RGB24(0x7dd3fc), // 天蓝
			punct: gfx.RGB24(0x94a3b8), // 石板灰
		}
	}
	return jsonColors{
		key:   gfx.RGB24(0x7c3aed), // 紫
		str:   gfx.RGB24(0x0f7b3f), // 绿
		num:   gfx.RGB24(0xb45309), // 棕橙
		lit:   gfx.RGB24(0x0369a1), // 蓝
		punct: gfx.RGB24(0x64748b), // 灰
	}
}

// highlightJSONLine 把一行 JSON 切成带色 token：字符串后跟冒号算「键」，否则算「字符串值」；
// 数字、true/false/null、标点各成一色。逐行足够——JSON 字符串不含裸换行。
// dst 是组件复用的切片，本函数截零后追加，不额外分配。
func highlightJSONLine(line string, col jsonColors, dst []components.CodeEditorRun) []components.CodeEditorRun {
	dst = dst[:0]
	add := func(start, end int, c gfx.Color) {
		if end > start {
			dst = append(dst, components.CodeEditorRun{Start: start, End: end, Color: c})
		}
	}
	for i := 0; i < len(line); {
		switch c := line[i]; {
		case c == ' ' || c == '\t':
			i++
		case c == '"':
			j := scanString(line, i) // 返回闭合引号之后的下标
			add(i, j, col.str)
			if isKey(line, j) {
				// 覆盖刚追加的这段为「键」色。
				dst[len(dst)-1].Color = col.key
			}
			i = j
		case c == '{' || c == '}' || c == '[' || c == ']' || c == ',' || c == ':':
			add(i, i+1, col.punct)
			i++
		case c == 't' || c == 'f' || c == 'n':
			if n, ok := scanLiteral(line, i); ok {
				add(i, n, col.lit)
				i = n
			} else {
				i++
			}
		case c == '-' || c == '+' || (c >= '0' && c <= '9'):
			j := i
			for j < len(line) && isNumByte(line[j]) {
				j++
			}
			add(i, j, col.num)
			i = j
		default:
			i++ // 非法/多余字节：留默认色
		}
	}
	return dst
}

// scanString 从开引号 i 扫到闭引号之后（含转义 \\）；未闭合则到行尾。
func scanString(line string, i int) int {
	for j := i + 1; j < len(line); {
		switch line[j] {
		case '\\':
			j += 2
		case '"':
			return j + 1
		default:
			j++
		}
	}
	return len(line)
}

// isKey 判断一个字符串 token（结束于 end）后面跳空格是否紧跟冒号。
func isKey(line string, end int) bool {
	for k := end; k < len(line); k++ {
		if line[k] == ' ' || line[k] == '\t' {
			continue
		}
		return line[k] == ':'
	}
	return false
}

// scanLiteral 匹配 true/false/null，返回结束下标与是否命中（后随须是非字母）。
func scanLiteral(line string, i int) (int, bool) {
	for _, w := range [...]string{"true", "false", "null"} {
		if hasWordAt(line, i, w) {
			return i + len(w), true
		}
	}
	return 0, false
}

func hasWordAt(line string, i int, w string) bool {
	if i+len(w) > len(line) || line[i:i+len(w)] != w {
		return false
	}
	if j := i + len(w); j < len(line) {
		c := line[j]
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func isNumByte(c byte) bool {
	return c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E' || (c >= '0' && c <= '9')
}
