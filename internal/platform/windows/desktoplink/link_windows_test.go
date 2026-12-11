package desktoplink

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// readLink 回读 .lnk 的 TargetPath 与 Arguments（WScript 能直接再载入它）。
func readLink(t *testing.T, link string) (string, string) {
	t.Helper()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop';$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:GX_LINK);$s.TargetPath;$s.Arguments`)
	cmd.Env = append(os.Environ(), "GX_LINK="+link)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("readback: %s, %v", out, err)
	}
	body := strings.TrimRight(string(out), "\r\n")
	target, args := body, ""
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		target, args = body[:i], body[i+1:]
	}
	return target, args
}

func TestDesktopLinkPointsToHostedExeAndDoesNotReplace(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable() // 拿一个真实绝对路径当"托管真身"
	if err != nil {
		t.Fatal(err)
	}
	link, err := createIn(dir, "测试 轻截", exe)
	if err != nil {
		t.Fatal(err)
	}
	gotTarget, gotArgs := readLink(t, link)
	if filepath.Clean(gotTarget) != filepath.Clean(exe) {
		t.Fatalf("target=%q want %q", gotTarget, exe)
	}
	if gotArgs != "" {
		t.Fatalf("快捷方式不该带参数，got %q", gotArgs)
	}
	// 换指（版本切换跟链）：指到另一个路径。
	other := filepath.Join(dir, "下一版.exe")
	if err := Repoint(link, other); err != nil {
		t.Fatal(err)
	}
	if got, _ := readLink(t, link); filepath.Clean(got) != filepath.Clean(other) {
		t.Fatalf("repoint target=%q want %q", got, other)
	}
	// 同名他人条目绝不覆盖（含 Repoint 只认 .lnk 的闸）。
	foreign := filepath.Join(dir, "foreign.txt")
	if err := os.WriteFile(foreign, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Repoint(foreign, exe); err == nil {
		t.Fatal("repoint accepted non-lnk path")
	}
	if _, err := os.ReadFile(foreign); err != nil {
		t.Fatalf("foreign entry changed: %v", err)
	}
}
