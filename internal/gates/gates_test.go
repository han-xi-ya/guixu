package gates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 这个包的判据必须**自己证明自己抓得住红**（红线 D8）。
// 每条规矩配一个突变测试：造一个违规，然后确认判据变红。

// 判据跑起来时，工作目录是包目录，判据用 RepoRoot 定位仓库。
func repoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(RepoRoot)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// 临时造一个违规文件，跑完删掉。
//
// **连空目录一起删** —— 只删文件会留下空目录，而空目录会让判据
// 以为"该目录已存在"，走到与"没有夹具"不同的分支上（第一版就踩了这个：
// 判据说"internal/modules 还不存在"但目录其实在，是上一轮夹具留下的残骸）。
func withTempFile(t *testing.T, relPath, content string) {
	t.Helper()
	// 夹具命名空间约定：文件名或父目录名必须以 zz 开头。
	// 与 spec_test.go 的跳过规则**配对**——那边跳过 zz_* 是为了避开
	// 包间并发时的瞬态假红；这边保证所有夹具确实落在那个命名空间里，
	// 于是"跳过"就不会变成把产品代码藏起来的后门（红线 F7/F9）。
	base := filepath.Base(relPath)
	parent := filepath.Base(filepath.Dir(relPath))
	if !strings.HasPrefix(base, "zz") && !strings.HasPrefix(parent, "zz") {
		t.Fatalf("突变夹具必须放在 zz 命名空间：%s（文件名或父目录要以 zz 开头）", relPath)
	}
	root := repoRoot(t)
	full := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(full)
	t.Cleanup(func() {
		os.Remove(full)
		// 从深到浅删空目录，删到 internal 为止
		for d := dir; d != root && len(d) > len(root); d = filepath.Dir(d) {
			if err := os.Remove(d); err != nil {
				break // 非空或不存在，停
			}
		}
	})
}

// --- 判据 1：syscall 收口 ---

// 突变：往 platform 之外放一个 import x/sys/windows ⇒ 判据必须红。
func TestSyscallContainmentCatchesViolation(t *testing.T) {
	withTempFile(t, filepath.Join("internal", "ledger", "zz_syscall_mutant.go"),
		"package ledger\n\nimport _ \"golang.org/x/sys/windows\"\n")

	res := SyscallContainment()
	if res.OK {
		t.Fatal("平台层之外出现 syscall 导入，判据却判通过 —— 判据抓不住红")
	}
	if !strings.Contains(res.Message, "syscall") {
		t.Errorf("失败原因没写清: %q", res.Message)
	}
}

// 对照：平台层**之内**放同样的 import ⇒ 判据必须放行。
func TestSyscallContainmentAllowsPlatformLayer(t *testing.T) {
	withTempFile(t, filepath.Join("internal", "platform", "windows", "zz_ok_mutant.go"),
		"package windows\n\nimport _ \"golang.org/x/sys/windows\"\n")

	res := SyscallContainment()
	if !res.OK && !res.Skipped {
		t.Errorf("平台层内的 syscall 被误判违规: %q", res.Message)
	}
}

// --- 判据 2：方言预算 ---

// 突变：造一个超预算的模块 ⇒ 判据必须红。
func TestDialectBudgetCatchesViolation(t *testing.T) {
	over := strings.Repeat("// 占位一行\n", DialectCap+10)
	withTempFile(t, filepath.Join("internal", "modules", "zzmutant", "logic.go"),
		"package zzmutant\n\n"+over)

	res := DialectBudget()
	if res.OK {
		t.Fatal("方言超预算，判据却判通过 —— 判据抓不住红")
	}
	if !strings.Contains(res.Message, "zzmutant") {
		t.Errorf("失败原因没点名是哪家: %q", res.Message)
	}
}

// 对照：预算内的模块必须放行。
func TestDialectBudgetAllowsWithinBudget(t *testing.T) {
	within := strings.Repeat("// 占位一行\n", 10)
	withTempFile(t, filepath.Join("internal", "modules", "zzok", "logic.go"),
		"package zzok\n\n"+within)

	res := DialectBudget()
	if !res.OK {
		t.Errorf("预算内的方言被误判违规: %q", res.Message)
	}
}

// --- 判据 3：依赖方向 ---

// 突变：让 ui 反向依赖 engine ⇒ 判据必须红。
func TestDependencyDirectionCatchesViolation(t *testing.T) {
	withTempFile(t, filepath.Join("internal", "ui", "zz_dep_mutant.go"),
		"package ui\n\nimport _ \"guixu/internal/engine\"\n")

	res := DependencyDirection()
	if res.OK {
		t.Fatal("UI 反向依赖引擎，判据却判通过 —— 判据抓不住红")
	}
	if !strings.Contains(res.Message, "ui") {
		t.Errorf("失败原因没写清: %q", res.Message)
	}
}

// 对照：允许的方向必须放行。
func TestDependencyDirectionAllowsAllowed(t *testing.T) {
	withTempFile(t, filepath.Join("internal", "ui", "zz_dep_ok_mutant.go"),
		"package ui\n\nimport _ \"guixu/internal/spec\"\n")

	res := DependencyDirection()
	if !res.OK {
		t.Errorf("允许的依赖被误判违规: %q", res.Message)
	}
}

// --- 判据 4：产物体积闸 ---

// 判据在产物不在时必须**明说跳过**，不许判成通过。
func TestExeBudgetSkipsWhenArtifactMissing(t *testing.T) {
	res := exeBudget(filepath.Join(t.TempDir(), "missing.exe"))
	if res.OK {
		t.Fatal("产物不在却判通过 —— 拿'没测到'当通过了")
	}
	if !res.Skipped {
		t.Errorf("产物不在应该是跳过而不是失败: %+v", res)
	}
	if !strings.Contains(res.Message, "跳过") {
		t.Errorf("跳过消息没写明: %q", res.Message)
	}
}

func TestExeBudgetRejectsInvalidArtifacts(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.exe")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "broken.exe")
	if err := os.WriteFile(broken, []byte("MZ"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, empty, broken} {
		if r := exeBudget(path); r.OK || r.Skipped {
			t.Errorf("%s 应失败：%+v", path, r)
		}
	}
}

func TestExeBudgetWindowsSubsystemAndSize(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "host.exe")
	for _, gui := range []bool{false, true} {
		args := []string{"build", "-o", exe}
		if gui {
			args = append(args, "-ldflags=-H=windowsgui")
		}
		cmd := exec.Command("go", append(args, src)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off", "GO111MODULE=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		if r := exeBudget(exe); r.OK != gui || r.Skipped {
			t.Fatalf("GUI=%t：%+v", gui, r)
		}
	}
	limit := int64(ExeBudgetMiB) << 20
	for _, size := range []int64{limit, limit + 1} {
		if err := os.Truncate(exe, size); err != nil {
			t.Fatal(err)
		}
		if r := exeBudget(exe); r.OK != (size == limit) || r.Skipped {
			t.Errorf("%d 字节：%+v", size, r)
		}
	}
}

// --- 汇总 ---

// 所有判据跑一遍都不该 panic，且跳过必须显式标 Skipped。
func TestAllGatesRunCleanly(t *testing.T) {
	for _, r := range All() {
		if r.Name == "" {
			t.Errorf("有判据没名字: %+v", r)
		}
		if !r.OK && !r.Skipped && r.Message == "" {
			t.Errorf("判据 %s 失败但没写原因", r.Name)
		}
		t.Log(r.String())
	}
}
