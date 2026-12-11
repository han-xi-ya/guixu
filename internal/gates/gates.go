// Package gates 是**地基的机械保证**。
//
// 这个包的存在理由：地基文档写一百条规矩，若没有一条卡住，就等于没写
// （红线 F7 的一条反面教训）。所以**每条地基规矩都必须在这里落成一条判据**，
// 且每条判据都必须用**突变验证**证明它抓得住红（红线 D8）。
//
// 当前落地的规矩（与地基的"三条硬规矩"一一对应）：
//
//  1. syscall 只许出现在 internal/platform/windows
//  2. 每家软件的差异只许出现在 internal/spec
//  3. 一个模块的方言行数有上限
//
// 另有三条来自旧实现`cargo xtask check` 的对应物：
//
//  4. 产物体积闸（≤ 20 MiB，UPX 退役后按未压缩产物实测定线，2026-12-11 为内置随附 exe 上浮，见 budget.go 注释）
//  5. 空闲内存闸（≤ 70 MiB，同上）
//  6. 依赖方向闸（单向，不许回头）
//
// 机主 2026-12-08 裁定「旧实现终将消失，只剩归墟」之后新加的两条（own.go）：
//
//  7. 归墟自己的落位树必须合两层契约且有锚点（own-layout）
//  8. 归墟自己的账必须与现场双向对得上（own-ledger-truth）
package gates

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// RepoRoot 是仓库根目录。
//
// **必须是绝对路径，且不依赖 cwd** —— 判据跑在哪儿 cwd 就是哪儿：
// 跑 `go test` 时 cwd = internal/gates，跑 `build/guixu.exe check` 时 cwd = 随便哪。
// 相对路径 "../.." 在前者指向仓库根，在后者指向**仓库外**（第一版就是这么扫飞出去的）。
//
// 定位办法（按优先级）：
//  1. 源码位置（`runtime.Caller`）—— go test 时最准；
//  2. 可执行文件位置向上找 —— 跑已构建产物时用；
//  3. cwd 向上找 `module guixu` 的 go.mod —— 兜底。
var RepoRoot = findRepoRoot()

// findRepoRoot 定位仓库根。
func findRepoRoot() string {
	// 1) 源码位置：internal/gates/gates.go → 上溯两层
	if _, file, _, ok := runtime.Caller(0); ok {
		dir := filepath.Dir(file)
		cand := filepath.Clean(filepath.Join(dir, "..", ".."))
		if hasGuixuModule(cand) {
			return cand
		}
	}
	// 2) 可执行文件位置向上找
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 5; i++ {
			if hasGuixuModule(dir) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// 3) cwd 向上找
	if dir, err := os.Getwd(); err == nil {
		for {
			if hasGuixuModule(dir) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "."
}

// hasGuixuModule 看某目录是不是归墟仓库根。
func hasGuixuModule(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	return err == nil && strings.Contains(string(b), "module guixu")
}

// Result 是一条判据的结果。
type Result struct {
	// Name 是判据名。
	Name string
	// OK 是通过与否。
	OK bool
	// Message 是说明（失败时必填）。
	Message string
	// Skipped 表示这条判据本次没跑（**跳过 ≠ 通过**，红线 E3）。
	Skipped bool
}

// String 把结果渲染成一行。
func (r Result) String() string {
	switch {
	case r.Skipped:
		return fmt.Sprintf("SKIP %-28s %s", r.Name, r.Message)
	case r.OK:
		return fmt.Sprintf("OK   %-28s %s", r.Name, r.Message)
	default:
		return fmt.Sprintf("FAIL %-28s %s", r.Name, r.Message)
	}
}

// All 按固定顺序跑全部判据。
func All() []Result {
	return []Result{
		SyscallContainment(),
		DialectBudget(),
		DependencyDirection(),
		LegacyFreeRuntime(),
		OwnLayout(),
		OwnLedgerTruth(),
		InstallReceipt(),
		UINumericSingleSource(),
	}
}

func scanFailure(name string, err error) Result {
	return Result{Name: name, Message: fmt.Sprintf("源码扫描未完成：%v", err)}
}

// 仓库级扫描排除非源码树；指定包的扫描检查其所有子目录。
func walkGoFiles(root string, repoWide bool) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(path string, info os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root && !info.IsDir() {
			return fmt.Errorf("%s 不是源码目录", root)
		}
		if info.IsDir() {
			if repoWide {
				switch info.Name() {
				case ".git", "build", "vendor", "docs":
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}
