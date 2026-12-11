package desktoplink

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// readLink 回读 .lnk 的 TargetPath 与 Arguments（WScript 能直接再载入它）。
//
// runner 上刚写完/改指完的 .lnk 会撞 Defender 实时扫描与 COM 的读写竞态，
// 第一口可能读出**空 shortcut**（CreateShortcut 对看不见完成写入的文件返回空对象）。
// 空结果不是事实，是还没就位——有界重试到非空或超时。
func readLink(t *testing.T, link string) (string, string) {
	t.Helper()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command",
			`$ErrorActionPreference='Stop';$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:GX_LINK);$s.TargetPath;$s.Arguments`)
		cmd.Env = append(os.Environ(), "GX_LINK="+link)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("readback: %s, %v", out, err)
		}
		body := strings.TrimRight(string(out), "\r\n")
		if body != "" || time.Now().After(deadline) {
			target, args := body, ""
			if i := strings.IndexByte(body, '\n'); i >= 0 {
				target, args = body[:i], body[i+1:]
			}
			return target, args
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestDesktopLinkPointsToHostedExeAndDoesNotReplace(t *testing.T) {
	dir := t.TempDir()
	// "托管真身"用自造文件：os.Executable() 在 runner 上是 8.3 短路径
	// （RUNNER~1），WScript 存短读长的口径差会把断言拖进环境噪声。
	exe := filepath.Join(dir, "hosted.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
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
