//go:build windows

package autostart

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// 只在唯一的测试键下写值；不接触用户真实的 Run 键。
func TestIsolatedReadback(t *testing.T) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf(`Software\guixu-autostart-test-%x`, id)
	checkOff := func() {
		t.Helper()
		if cmd, on, err := read(path); cmd != "" || on || err != nil {
			t.Fatalf("want missing; got %q, %v, %v", cmd, on, err)
		}
	}
	checkOff()
	k, existed, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if existed {
		t.Fatal("test key collision")
	}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	if err := k.SetStringValue("旧实现", "neighbor"); err != nil {
		t.Fatal(err)
	}
	checkOff()
	if err := setArgs(path, "--minimized"); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if cmd, on, err := read(path); cmd != `"`+exe+`" --minimized` || !on || err != nil {
		t.Fatalf("wrong enabled state: %q, %v, %v", cmd, on, err)
	}
	const stale = `"C:\old location\different.exe"`
	if err := k.SetStringValue("guixu", stale); err != nil {
		t.Fatal(err)
	}
	if cmd, on, err := read(path); cmd != stale || on || err == nil {
		t.Fatalf("wrong stale state: %q, %v, %v", cmd, on, err)
	}
	if err := k.SetDWordValue(ValueName, 1); err != nil {
		t.Fatal(err)
	}
	if _, on, err := read(path); on || err == nil {
		t.Fatalf("unexpected type reported as normal: %v, %v", on, err)
	}
	for range 2 {
		if err := disable(path); err != nil {
			t.Fatal(err)
		}
		checkOff()
	}
	if v, _, err := k.GetStringValue("旧实现"); v != "neighbor" || err != nil {
		t.Fatalf("neighbor changed: %q, %v", v, err)
	}
}

func TestDeniedIsNotOff(t *testing.T) {
	if _, on, err := readError(syscall.ERROR_ACCESS_DENIED); on || !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("access denied reported as %v, %v", on, err)
	}
}

// TestParseExe —— 解析 Run 值里的可执行文件路径。
func TestParseExe(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`"C:\Program Files\guixu\guixu.exe" --minimized`, `C:\Program Files\guixu\guixu.exe`},
		{`C:\guixu\guixu.exe`, `C:\guixu\guixu.exe`},
		{`C:\guixu\guixu.exe --minimized`, `C:\guixu\guixu.exe`},
		{`  "C:\guixu\guixu.exe"  `, `C:\guixu\guixu.exe`},
		{``, ``},
	}
	for _, c := range cases {
		if got := parseExe(c.in); got != c.want {
			t.Fatalf("parseExe(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}
