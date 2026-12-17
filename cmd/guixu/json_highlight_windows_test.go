package main

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
)

func TestHighlightJSONLine(t *testing.T) {
	key := gfx.Color{Red: 1}
	str := gfx.Color{Green: 1}
	num := gfx.Color{Blue: 1}
	lit := gfx.Color{Red: 1, Green: 1}
	punct := gfx.Color{Red: 1, Blue: 1}
	col := jsonColors{key: key, str: str, num: num, lit: lit, punct: punct}

	line := `  "name": "归墟", "n": 2, "ok": true`
	runs := highlightJSONLine(line, col, nil)

	// 有序且不重叠。
	for i := 1; i < len(runs); i++ {
		if runs[i].Start < runs[i-1].End {
			t.Fatalf("token 区间重叠或乱序：%+v", runs)
		}
	}
	at := func(sub string) gfx.Color {
		p := strings.Index(line, sub)
		if p < 0 {
			t.Fatalf("样例里没有 %q", sub)
		}
		for _, r := range runs {
			if p >= r.Start && p < r.End {
				return r.Color
			}
		}
		t.Fatalf("%q 处没有上色 token", sub)
		return gfx.Color{}
	}
	if c := at(`"name"`); c != key {
		t.Errorf("键 name 颜色不对")
	}
	if c := at(`归`); c != str {
		t.Errorf("字符串值 归墟 颜色不对")
	}
	if c := at(`"n"`); c != key {
		t.Errorf("键 n 颜色不对")
	}
	if c := at(`2`); c != num {
		t.Errorf("数字 2 颜色不对")
	}
	if c := at(`true`); c != lit {
		t.Errorf("字面量 true 颜色不对")
	}
	if c := at(`:`); c != punct {
		t.Errorf("冒号颜色不对")
	}
}
