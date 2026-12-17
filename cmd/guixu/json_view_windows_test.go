package main

import "testing"

// TestFormatJSON 锁住手写格式化器的行为：保序、排序、数字原样、空容器不留尾随错误、
// 非法/尾随内容报错。此前闭合分隔符未消费导致任何对象/数组都报「多余内容」，
// 验收只点按钮不校验输出，没抓到——这个测试补上。
func TestFormatJSON(t *testing.T) {
	got, err := formatJSON([]byte(`{"b":1,"a":[{"z":true},"x"],"n":1.50}`), "  ", false)
	if err != nil {
		t.Fatalf("格式化失败：%v", err)
	}
	want := "{\n  \"b\": 1,\n  \"a\": [\n    {\n      \"z\": true\n    },\n    \"x\"\n  ],\n  \"n\": 1.50\n}"
	if got != want {
		t.Fatalf("保序结果不符：\n got=%q\nwant=%q", got, want)
	}

	got, err = formatJSON([]byte(`{"b":1,"a":2}`), "  ", true)
	if err != nil {
		t.Fatalf("排序键失败：%v", err)
	}
	if want := "{\n  \"a\": 2,\n  \"b\": 1\n}"; got != want {
		t.Fatalf("排序结果不符：got=%q want=%q", got, want)
	}

	for _, in := range []string{`{}`, `[]`, `{"k":[]}`, `{"k":{}}`, `[1,[2,3],{"x":null}]`, `"str"`, `123`, `true`, `null`} {
		if _, err := formatJSON([]byte(in), "  ", false); err != nil {
			t.Errorf("合法输入 %s 却报错：%v", in, err)
		}
	}
	for _, in := range []string{`{"a":1,}`, `{"a":1} {"b":2}`, `{`, `abc`, `[1,2`, ` `} {
		if _, err := formatJSON([]byte(in), "  ", false); err == nil {
			t.Errorf("非法输入 %s 未报错", in)
		}
	}
}
