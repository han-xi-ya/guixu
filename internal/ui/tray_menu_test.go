package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	// 空清单落盘 = 删文件（没有条目就没有文件）。
	if err := SaveTrayEntries(root, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "state", trayConfigName)); !os.IsNotExist(err) {
		t.Fatal("空保存应删文件")
	}
	// 文件不存在 = 空清单，不算错。
	got, err = LoadTrayEntries(root)
	if err != nil || len(got) != 0 {
		t.Fatalf("缺文件应给空清单：%v %+v", err, got)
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
