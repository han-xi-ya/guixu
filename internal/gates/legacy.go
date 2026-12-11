package gates

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
)

// 本文件是「**运行时零依赖外部工具箱**」这条纪律的机械保证。
//
// 口径不是"少依赖一点"，而是：归墟自己取数、自己装、自己记账、自己起停，
// 不读任何别家工具的账本或数据根。这条只要有一处代码路径没做到，
// 依赖对象哪天不在，归墟就以某种方式崩：
//   - 界面还去读外家账 ⇒ 外根一删，主窗口开出来是无账；
//   - 装链还去外根找文件 ⇒ 装不了新的，也补不了旧的；
//   - 自启键还写别人家的值名 ⇒ 重启后归墟不在场。
//
// 所以这里两条判据：
//
//  1. `legacy-free-runtime`：**运行时的包**（引擎/界面/热键/家底/取数/解包/平台层）
//     里不许出现指向外部工具箱的路径或标识；
//  2. `install-receipt`：归墟自己的账里每一条落位都要有**可信凭据**
//     （自己装的必须有官方摘要 + 主程序自哈希；搬进来的必须有来源目录与规模）。
//
// # 例外是写明的，不是"查不到就放过"（红线 F9）
//
// 允许出现这些字样的只有本文件 —— 判据自身必然要写出被查的字符串（白名单最小的那一档）。

// legacyWords 是运行时代码里不许出现的外部工具箱指涉（字符串字面量与标识符都算）。
var legacyWords = []string{"hanxi", "baigong", "hanxidata", "baigongdata"}

// legacyFreeDirs 是被这条判据守着的**运行时包**。
var legacyFreeDirs = []string{
	"internal/engine",
	"internal/ui",
	"internal/hotkey",
	"internal/dataroot",
	"internal/artifact",
	"internal/unpack",
	"internal/platform",
	"internal/spec",
}

// LegacyFreeRuntime：**运行时的包不认得旧实现**。
//
// 判法用 AST（红线 F8）：只看**字符串字面量与标识符**，注释里解释
// "为什么参考了旧家的实证"是允许的、也是我们要留下的知识。
func LegacyFreeRuntime() Result {
	const name = "legacy-free-runtime"
	var offenders []string
	for _, dir := range legacyFreeDirs {
		paths, err := walkGoFiles(filepath.Join(RepoRoot, dir), false)
		if err != nil {
			return scanFailure(name, err)
		}
		for _, path := range paths {
			rel, _ := filepath.Rel(RepoRoot, path)
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return scanFailure(name, err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.Ident:
					if hit := legacyHit(node.Name); hit != "" {
						offenders = append(offenders, fmt.Sprintf("%s 的标识符 %s",
							filepath.ToSlash(rel), node.Name))
					}
				case *ast.BasicLit:
					if node.Kind != token.STRING {
						return true
					}
					s := unquoteLit(node.Value)
					if hit := legacyHit(s); hit != "" {
						offenders = append(offenders, fmt.Sprintf("%s 的字面量含 %q",
							filepath.ToSlash(rel), hit))
					}
				}
				return true
			})
		}
	}
	if len(offenders) > 0 {
		return Result{Name: name, Message: fmt.Sprintf(
			"运行时代码里还认得外部工具箱（%d 处）：%s —— 依赖它们，它们哪天不在这些路径全部失效",
			len(offenders), strings.Join(offenders, "; "))}
	}
	return Result{Name: name, OK: true,
		Message: fmt.Sprintf("运行时包不引用旧实现（查了 %d 处目录）", len(legacyFreeDirs))}
}

// legacyHit 返回命中的旧家字样（不区分大小写）。
func legacyHit(s string) string {
	low := strings.ToLower(s)
	for _, w := range legacyWords {
		if strings.Contains(low, w) {
			return w
		}
	}
	return ""
}

func unquoteLit(raw string) string {
	if len(raw) >= 2 {
		if raw[0] == '"' && raw[len(raw)-1] == '"' {
			return strings.ReplaceAll(raw[1:len(raw)-1], `\"`, `"`)
		}
		if raw[0] == '`' && raw[len(raw)-1] == '`' {
			return raw[1 : len(raw)-1]
		}
	}
	return raw
}

// hexRe 是 sha256 十六进制串的形状。
var hexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// InstallReceipt：**账里每一条落位都要有可信凭据**，且凭据形状可验证。
//
// 为什么这条必须存在（不只是"装机时会校验"）：
//
//	装的那一刻校验过，不代表一年后盘上还是那个东西 ——
//	实测 airsnip **上游会自己覆盖托管目录里的 exe**（spec 的 SelfUpdateConflicts 位，
//	旧实现侧 instance/config.go:13-31 实证）。没有留下官方摘要与主程序自哈希，
//	"还是不是当初装的那份"这句话就永远说不出来（红线 B5）。
//
// 三类要求：
//   - 自己从上游装的（fetch）：**必须有 64 位官方摘要 + 64 位主程序自哈希 + 资产名 + 来源 URL**；
//   - 搬进来的（adopt）：必须有来源目录与规模（它没有上游摘要，因为不是从上游拿的）；
//   - 未知来源：直接红（不许悄悄新增一种来源而不同步这条判据）。
//
// 账本不存在时跳过（跳过 ≠ 通过）。
func InstallReceipt() Result { return installReceiptIn(dataroot.Root()) }

func installReceiptIn(root string) Result {
	const name = "install-receipt"
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return Result{Name: name, Message: err.Error()}
	}
	if _, serr := statDir(filepath.Join(root, "state")); serr != nil {
		return Result{Name: name, Skipped: true,
			Message: fmt.Sprintf("%s 不存在（还没落位过任何一家）—— 跳过 ≠ 通过", root)}
	}
	var problems []string
	for _, id := range sortedKeys(led.Entries) {
		e := led.Entries[id]
		for _, v := range e.Versions {
			rec, ok := e.Takeovers[v]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s %s：没有凭据记录", id, v))
				continue
			}
			kind := e.KindOf(v)
			switch kind {
			case ledger.KindFetch:
				if !hexRe.MatchString(rec.ZipSHA256) {
					problems = append(problems, fmt.Sprintf(
						"%s %s：自己装的却没有 64 位官方摘要（%q）—— 无摘要不装这条闸形同虚设",
						id, v, rec.ZipSHA256))
				}
				if !hexRe.MatchString(rec.ExeSHA256) {
					problems = append(problems, fmt.Sprintf(
						"%s %s：没有主程序自哈希，日后说不出「这份 exe 还是不是当初装的」", id, v))
				}
				if rec.Asset == "" || rec.URL == "" {
					problems = append(problems, fmt.Sprintf(
						"%s %s：来源留痕不全（资产名或 URL 为空）", id, v))
				}
			case ledger.KindAdopt:
				if rec.FromDir == "" {
					problems = append(problems, fmt.Sprintf("%s %s：搬迁记录没有来源目录", id, v))
				}
			default:
				problems = append(problems, fmt.Sprintf(
					"%s %s：落位来源是未知的 %q —— 新增来源要同步这条判据", id, v, kind))
			}
			if rec.Files <= 0 {
				problems = append(problems, fmt.Sprintf("%s %s：凭据里的文件数=%d", id, v, rec.Files))
			}
		}
	}
	if len(problems) > 0 {
		return Result{Name: name, Message: fmt.Sprintf(
			"落位凭据不完整（%d 处）：%s", len(problems), strings.Join(problems, "; "))}
	}
	if len(led.Entries) == 0 {
		return Result{Name: name, Skipped: true,
			Message: "账本在但一条落位都没有 —— 跳过 ≠ 通过"}
	}
	return Result{Name: name, OK: true,
		Message: fmt.Sprintf("凭据齐全：%d 家每一版都有来源与摘要", len(led.Entries))}
}
