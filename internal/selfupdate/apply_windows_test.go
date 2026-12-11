//go:build windows

package selfupdate

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Apply 的文件系统事实（真机上的"运行中改名"靠的是 MoveFileEx 语义，
// 测试用普通文件模拟同样两步：改名让位 + 顶位，断言的是**落位与回滚**）。

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readOr(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s 失败：%v", filepath.Base(path), err)
	}
	return string(b)
}

func TestApplyReplacesAndStashesOld(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "guixu.exe")
	fresh := filepath.Join(dir, "guixu-new.exe")
	write(t, exe, "旧版")
	write(t, fresh, "新版")
	if err := Apply(exe, fresh); err != nil {
		t.Fatal(err)
	}
	if got := readOr(t, exe); got != "新版" {
		t.Errorf("原路径上不是新版：%q", got)
	}
	if got := readOr(t, OldPath(exe)); got != "旧版" {
		t.Errorf("旧版没原样暂存在 .old：%q", got)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Error("新件顶位后临时件还留着")
	}
}

// 半路失败（第二步顶位失败）必须**回滚**且不留悬空 .old。
// 用"新件不存在"触发第二步失败——这是最直白的顶位不了。
func TestApplyRollbackLeavesNoDanglingOld(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "guixu.exe")
	write(t, exe, "旧版")
	missing := filepath.Join(dir, "并不存在的新件.exe")
	err := Apply(exe, missing)
	if err == nil {
		t.Fatal("新件不存在还报成功")
	}
	if got := readOr(t, exe); got != "旧版" {
		t.Errorf("回滚后原路径内容不对：%q", got)
	}
	if _, err := os.Stat(OldPath(exe)); !os.IsNotExist(err) {
		t.Error("回滚后 .old 悬空")
	}
}

// 上次的 .old 残留要先让位；让不了（如被别的进程攥着）如实报错，
// 报错时当前 exe 必须**还没被动过**。
func TestApplyStaleOldCleared(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "guixu.exe")
	fresh := filepath.Join(dir, "guixu-new.exe")
	write(t, exe, "旧版")
	write(t, OldPath(exe), "上上次残留")
	write(t, fresh, "新版")
	if err := Apply(exe, fresh); err != nil {
		t.Fatal(err)
	}
	if got := readOr(t, OldPath(exe)); got != "旧版" {
		t.Errorf("上次的残留没被这次让位覆盖：%q", got)
	}
	if got := readOr(t, exe); got != "新版" {
		t.Errorf("顶位没成：%q", got)
	}
}

func TestApplyEmptyPathsRejected(t *testing.T) {
	if err := Apply("", "x"); err == nil {
		t.Error("空 exe 路径该拒")
	}
	if err := Apply("x", ""); err == nil {
		t.Error("空新件路径该拒")
	}
}

func TestChildEnvMarksHandoff(t *testing.T) {
	env := childEnv([]string{"PATH=C:\\x"})
	var found string
	kept := false
	want := RelaunchEnv + "=" + strconv.Itoa(os.Getpid())
	for _, kv := range env {
		if kv == want {
			found = kv
		}
		if kv == "PATH=C:\\x" {
			kept = true
		}
	}
	if found == "" {
		t.Errorf("交接标记没带上：%v", env)
	}
	if !kept {
		t.Error("childEnv 弄丢了原有环境变量")
	}
	// 输入切片不许被就地改写（os.Environ() 的返回被别处复用）。
	src := []string{"A=1"}
	childEnv(src)
	if len(src) != 1 {
		t.Errorf("childEnv 就地扩了调用方的切片：%v", src)
	}
}

func TestRelaunchMissingExeFails(t *testing.T) {
	err := Relaunch(filepath.Join(t.TempDir(), "并不存在.exe"))
	if err == nil || !strings.Contains(err.Error(), "并不存在") {
		t.Errorf("拉不存在的 exe 该如实报错：%v", err)
	}
}
