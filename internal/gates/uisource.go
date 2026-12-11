package gates

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

// 本文件卡的是**"数值与 URL 只在后端算一次"**这条纪律（对照清单第 4 节第 5 条）。
//
// 为什么这条值得机械化：界面一旦自己换算体积、自己拼仓库地址，
// 同一个事实就有了第二种说法。飘的时候没人报错 ——
// 屏上照样有数字，只是与账上的、与命令行的对不上（红线 F7 同族：口径分叉）。
//
// 实测依据：本轮在 `internal/ui/home.go` 里就有一份私有 `humanBytes`，
// 与 `engine.HumanBytes` 逐字重复。这条判据第一次跑就把它抓出来了。

// uiNumericDirs 是被这条判据守着的界面包。
var uiNumericDirs = []string{"internal/ui"}

// bannedUnits 是界面里不许出现的单位字面量。
//
// 判法用"包含"而不是"相等"：屏上的体积话术总长成 `约 2.0 MB` / `1.97 MiB`，
// 精确相等一条都抓不住（第一版写成 `" MB"` 带空格，夹具写 `"MB"` 就直接放过 ——
// 突变测试当场抓出这条判据自己漏判）。换算因子不在这里查，走 AST 的位移节点。
var bannedUnits = []string{"MiB", "KiB", "GiB", "MB", "KB", "GB"}

// bannedURLParts 是界面里不许拼的地址片段。
var bannedURLParts = []string{"https://", "http://", "github.com", "releases/tag"}

// UINumericSingleSource：**界面不许自己算数、自己拼 URL**。
//
// 判法用 AST（红线 F8）：只看字符串字面量与数字表达式，注释不算 ——
// 注释里写"这行显示 MiB"是允许的。
//
// 合法的做法：数值与地址由后端字段给（`ledger.SizeText`、`engine.RemoteRow.ReleaseURL` 等），
// 界面只搬运。
func UINumericSingleSource() Result {
	const name = "ui-numeric-single-source"
	var offenders []string
	for _, dir := range uiNumericDirs {
		paths, err := walkGoFiles(filepath.Join(RepoRoot, dir), false)
		if err != nil {
			return scanFailure(name, err)
		}
		for _, path := range paths {
			rel, _ := filepath.Rel(RepoRoot, path)
			rel = filepath.ToSlash(rel)
			// 注意：**不许**在这里跳过 `zz` 夹具 —— 突变测试就是要把夹具扫到才算数。
			// （第一版在这里加了"跳过 zz"，三条突变立刻全抓不住：判据看着绿、
			//  其实是把被查的对象排除了，正是红线 F7 说的"白名单开太大 = 判据成摆设"。）
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return scanFailure(name, err)
			}
			// import 路径本身就是字符串字面量（`"github.com/vivaui/viva/ui"`），
			// 不算"界面拼 URL"。第一版没排它，判据当场假红 ——
			// 是"干净现场必须绿"那条突变测试抓出来的（红线 D8 的正向用法）。
			imports := map[token.Pos]bool{}
			for _, imp := range f.Imports {
				imports[imp.Path.Pos()] = true
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.BasicLit:
					if node.Kind != token.STRING || imports[node.Pos()] {
						return true
					}
					s := unquoteLit(node.Value)
					for _, u := range bannedUnits {
						if strings.Contains(s, u) {
							offenders = append(offenders, fmt.Sprintf(
								"%s 的字面量含单位 %q —— 体积只能由后端算好给", rel, u))
						}
					}
					for _, u := range bannedURLParts {
						if strings.Contains(s, u) {
							offenders = append(offenders, fmt.Sprintf(
								"%s 的字面量含地址片段 %q —— URL 只能由后端拼好给", rel, u))
						}
					}
				case *ast.BinaryExpr:
					if node.Op == token.SHL {
						offenders = append(offenders, rel+" 里有位移换算（1<<N）—— 界面不许自己换算单位")
					}
				}
				return true
			})
		}
	}
	if len(offenders) > 0 {
		return Result{Name: name, Message: fmt.Sprintf(
			"界面自己算数/拼地址（%d 处）：%s", len(offenders), strings.Join(offenders, "; "))}
	}
	return Result{Name: name, OK: true,
		Message: "界面只搬运后端算好的数值与地址（单位换算与 URL 拼接零处）"}
}
