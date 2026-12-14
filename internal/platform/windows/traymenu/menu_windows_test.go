package traymenu

import "testing"

func TestRowAt(t *testing.T) {
	st := &menuState{scale: 1, items: []Item{{Label: "a"}, {Sep: true}, {Label: "b"}}}
	if got := st.rowAt(20, 15); got != 0 {
		t.Fatalf("第一行应命中 0，得 %d", got)
	}
	if got := st.rowAt(20, 45); got != -1 {
		t.Fatalf("分隔行不该命中，得 %d", got)
	}
	if got := st.rowAt(20, 75); got != 2 {
		t.Fatalf("第三行应命中 2，得 %d", got)
	}
	if got := st.rowAt(20, 9999); got != -1 {
		t.Fatalf("越界应 -1，得 %d", got)
	}
}

func TestIconDIB(t *testing.T) {
	const side = 8
	pix := make([]byte, side*side*4)
	for i := range pix {
		pix[i] = 255
	}
	hb := iconDIB(Item{Icon: pix, IconW: side, IconH: side, IconStride: side * 4}, 16)
	if hb == 0 {
		t.Fatal("DIB 生成失败")
	}
	pDeleteObject.Call(hb)
	if hb := iconDIB(Item{}, 16); hb != 0 {
		t.Fatal("空图标应给 0")
	}
}
