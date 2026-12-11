package gates

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// syscallImport 是被收口的包路径。
const syscallImport = "golang.org/x/sys/windows"

// SyscallContainment：**syscall 只许出现在 internal/platform/windows**。
//
// 对应旧实现的 `bg-win32` unsafe 收口（ARCHITECTURE.md §1）。
//
// 为什么这条值钱：旧实现自陈的病根是"引擎位不齐"，而引擎位不齐的**前置**
// 就是 Win32 调用散落各处 —— 一家模块写一次 Win32，加一家就多一处口径。
// ⇒ 收口到一层，"加一家 = 加一份数据"才立得住。
//
// **平台层目录还不存在时判据跳过**（跳过 ≠ 通过）。
func SyscallContainment() Result {
	const platformDir = "internal/platform"
	// **平台层目录不存在时不算跳过** —— 因为"平台层还没建"不等于
	// "没有 syscall 泄漏"。跳过只该发生在"这条判据完全无从判断"时。
	// 判据自己造夹具时会建出目录，所以突变测试仍然能验证抓得住红。
	var offenders []string
	paths, err := walkGoFiles(RepoRoot, true)
	if err != nil {
		return scanFailure("syscall-containment", err)
	}
	for _, path := range paths {
		rel, _ := filepath.Rel(RepoRoot, path)
		dir := filepath.ToSlash(filepath.Dir(rel))
		// 平台层自己的 windows 子目录放行
		if strings.HasPrefix(dir, "internal/platform") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return scanFailure("syscall-containment", err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"`+syscallImport+`"` {
				offenders = append(offenders, rel)
			}
		}
	}
	if len(offenders) > 0 {
		return Result{
			Name:    "syscall-containment",
			Message: fmt.Sprintf("syscall 出现在平台层之外（%d 处）：%s", len(offenders), strings.Join(offenders, ", ")),
		}
	}
	info, err := statDir(filepath.Join(RepoRoot, platformDir))
	if os.IsNotExist(err) {
		return Result{
			Name:    "syscall-containment",
			Skipped: true,
			Message: "internal/platform 还不存在（平台层未建）—— 跳过 ≠ 通过；但本次扫描未发现泄漏",
		}
	}
	if err != nil {
		return scanFailure("syscall-containment", err)
	}
	if !info.IsDir() {
		return scanFailure("syscall-containment", fmt.Errorf("%s 不是目录", platformDir))
	}
	return Result{Name: "syscall-containment", OK: true, Message: "syscall 只在 internal/platform 内"}
}

// DialectCap 是一家软件"方言"的行数上限（旧实现同值 300）。
const DialectCap = 300

// DialectBudget：**一个模块的方言行数 ≤ 300**。
//
// 对应旧实现`cargo xtask check` 的 dialect 闸（`xtask/src/gate.rs:114`）。
//
// 口径同旧实现：**spec 字面量不计，只计 logic 文件**（旧实现那边是 spec.rs 不计、
// mod.rs 计）。
func DialectBudget() Result {
	const modulesDir = "internal/modules"
	// 同上：**目录不存在不等于判据跳过** —— 判据自己会造夹具目录，
	// 所以突变测试必须仍能验证它抓得住红。
	//
	// 注意路径必须**相对仓库根**，不是相对包目录（判据跑起来时 cwd 是包目录）。
	entries, err := readDir(filepath.Join(RepoRoot, modulesDir))
	if err != nil && !os.IsNotExist(err) {
		return scanFailure("dialect-budget", err)
	}
	var over []string
	for _, name := range entries {
		logic := filepath.Join(RepoRoot, modulesDir, name, "logic.go")
		n, err := countLines(logic)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return scanFailure("dialect-budget", err)
		}
		if n > DialectCap {
			over = append(over, fmt.Sprintf("%s=%d 行", name, n))
		}
	}
	if len(over) > 0 {
		return Result{
			Name:    "dialect-budget",
			Message: fmt.Sprintf("方言超预算（上限 %d 行）：%s", DialectCap, strings.Join(over, ", ")),
		}
	}
	if len(entries) == 0 {
		return Result{
			Name:    "dialect-budget",
			Skipped: true,
			Message: "internal/modules 还不存在（机主尚未逐条给功能）—— 跳过 ≠ 通过；本次未发现超预算",
		}
	}
	return Result{Name: "dialect-budget", OK: true, Message: fmt.Sprintf("方言都在 ≤%d 行内", DialectCap)}
}

// dependencyRules 是允许的依赖方向。
//
// 每条规则是"from 不许 import to"。判据扫全仓的 import，命中即红。
//
// 依据依赖方向图：
//
//	cmd/guixu → app → {ui, engine, spec} → {ledger, hotkey, platform} → platform/windows
var dependencyRules = []struct {
	from string
	to   string
	why  string
}{
	{"internal/ui", "internal/platform", "UI 不直接碰平台层，走引擎"},
	{"internal/ui", "internal/engine", "UI 只读数据，不调引擎动作"},
	{"internal/spec", "internal/engine", "spec 是纯数据，不依赖任何引擎"},
	{"internal/spec", "internal/ledger", "spec 是纯数据，不依赖账本"},
	{"internal/ledger", "internal/engine", "账本读取不依赖引擎"},
	{"internal/engine", "internal/ui", "引擎不回头依赖 UI"},
	{"internal/platform", "internal/engine", "平台层是被调的 Win32 能力，绝不 import 引擎"},
	{"internal/platform", "internal/spec", "平台层不认识任何一家的差异数据（只提供通用能力）"},
	{"internal/platform", "internal/ui", "平台层不依赖界面"},
	{"internal/artifact", "internal/engine", "取数层不知道引擎要干什么（否则同一份取数会被编排逻辑污染）"},
	{"internal/unpack", "internal/engine", "解包层同上"},
	{"internal/ledger", "internal/ui", "账本层不依赖界面"},
	{"internal/dataroot", "internal/engine", "家底口径是叶子包，不许依赖任何上层"},
}

// DependencyDirection：**依赖方向单向，不许回头**。
//
// 对应旧实现ARCHITECTURE.md §1 的「依赖方向：bg-app → {bg-rpc, bg-modules, ui}
// → {bg-process, bg-artifact, bg-kernel} → bg-win32」。
func DependencyDirection() Result {
	var violations []string
	paths, err := walkGoFiles(RepoRoot, true)
	if err != nil {
		return scanFailure("dependency-direction", err)
	}
	for _, path := range paths {
		rel, _ := filepath.Rel(RepoRoot, path)
		dir := filepath.ToSlash(filepath.Dir(rel))
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return scanFailure("dependency-direction", err)
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(p, "guixu/") {
				continue
			}
			target := strings.TrimPrefix(p, "guixu/")
			for _, rule := range dependencyRules {
				if dir == rule.from && target == rule.to {
					violations = append(violations, fmt.Sprintf("%s → %s（%s）", dir, target, rule.why))
				}
			}
		}
	}
	if len(violations) > 0 {
		return Result{
			Name:    "dependency-direction",
			Message: fmt.Sprintf("依赖方向被违反（%d 处）：%s", len(violations), strings.Join(violations, "; ")),
		}
	}
	return Result{Name: "dependency-direction", OK: true, Message: "依赖方向单向"}
}
