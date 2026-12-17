package spec

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 这几条判据是**地基的机械保证**，不是文档里的一句话。
// 对应旧实现的 `cargo xtask check`：dialect 闸（方言 ≤300 行）+ unsafe 收口闸 + 预算闸。

const (
	// dialectCap 是一家软件「方言」的行数上限（旧实现同值 300）。
	//
	// 口径：**只算 logic 部分的 .go 文件**，spec 字面量本身不算
	//（旧实现那边是 spec.rs 不计、mod.rs 计）。
	dialectCap = 300

	// repoRoot 是仓库根（判据定位用）。
	repoRoot = "../.."
)

// 判据 1：**差异只许出现在本包** —— 本包之外不许硬编码具体软件名。
//
// 这条对应旧实现的"差异面抽成数据"的实际效果：加了新软件，
// 引擎与 UI 不该因为它而改代码。
//
// **判法用 AST，不看原始文本** —— 注释里解释"为什么"是允许的，
// 代码里硬编码才是差异面泄漏。（第一版用字符串匹配，注释里提一句
//
//	`heukms` 都被判红，那是误报；改用 AST 后只看标识符与字符串字面量。）
func TestOnlySpecPackageMentionsSoftwareNames(t *testing.T) {
	// 这些名字是已知软件标识。规则：**引擎层与 UI 层不许硬编码它们**。
	known := []string{
		"airsnip", "arke", "bcu", "bili23", "ccswitch", "clipboard", "dbx", "ddnsgo",
		"douzy", "eartrumpet", "envcheck", "everything", "fileshare", "flclash",
		"frpc", "gonavi", "guoheview", "heukms", "iphonemirror", "jsonfmt", "keyviz", "lan",
		"litemonitor", "mangodisk", "markeron", "memo", "modpath", "msgboard",
		"nanazip", "omp", "openidea", "papertodo", "paseo", "piclite", "piik",
		"portkill", "portscan", "publicip", "quicklook", "quickmenu", "rammap",
		"recordly", "rufus", "rustdesk", "sniplite", "snipaste", "softver", "sshkeys",
		"subnetdesk", "sysinfo", "terminal", "termora", "translucenttb",
		"webapp", "wechat", "wifi", "windterm", "wsl",
	}
	knownSet := map[string]bool{}
	for _, k := range known {
		knownSet[k] = true
	}

	// 允许出现这些名字的目录：**只有 spec 本包**。
	//
	// ledger 包（import 读两套旧账本）**不在白名单里** —— 它读的是现场数据，
	// 不该硬编码任何软件名；它需要的软件名来自它读出来的账本本身。
	// （第一版把 ledger 也放进白名单，突变验证时立刻抓不住 —— 白名单开太大，
	//  判据就成了摆设。这条记在红线表 F7。）
	allowed := map[string]bool{
		"internal/spec": true,
	}

	var offenders []string
	for _, gf := range scanProductGoFiles(t) {
		rel, path := gf.rel, gf.path
		dir := filepath.ToSlash(filepath.Dir(rel))
		if allowed[dir] {
			continue
		}
		// **测试文件排除**：夹具里必然要写软件名（那是验证数据，不是产品逻辑）。
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}

		// AST 走一遍：只看标识符与字符串字面量，注释不算
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("%s 解析失败: %v", rel, err)
		}
		// 窄豁免：一个功能包**可以叫自己的名字**（`package wechat`、目录基名）。
		// 这只放行与本文件所在目录基名完全相等的命中，跨功能引用（如 wechat 包里
		// 提 keyviz）照抓不误——豁免的是"自称"，不是"互称"。
		selfName := strings.ToLower(filepath.Base(dir))
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.Ident:
				if knownSet[strings.ToLower(node.Name)] && strings.ToLower(node.Name) != selfName {
					offenders = append(offenders, rel+": 标识符 "+node.Name)
				}
			case *ast.BasicLit:
				if node.Kind != token.STRING {
					return true
				}
				s, err := unquote(node.Value)
				if err != nil {
					return true
				}
				if knownSet[strings.ToLower(s)] && strings.ToLower(s) != selfName {
					offenders = append(offenders, rel+": 字符串 "+s)
				}
			}
			return true
		})
	}
	if len(offenders) > 0 {
		t.Errorf("spec 包之外硬编码了具体软件名（差异面泄漏）：\n  %s",
			strings.Join(offenders, "\n  "))
	}
}

// goFile 是一个待扫的产品 Go 文件。
type goFile struct{ rel, path string }

// productDirs 是本判据扫描的**产品包目录**。
//
// 为什么不用 filepath.Walk 扫全仓：`internal/gates` 的突变测试在**包间并发**
// 运行时会创建/删除目录（`internal/modules/zzmutant/` 等），Walk 递归到一半
// 会撞上 "GetFileAttributesEx: 系统找不到指定文件" 的瞬态错误 ——
// 全量 `go test ./...` 因此时红时绿，两次同样命令结论不同。
// ⇒ 扫**明确的产品包列表**，并且下面有判据保证这个列表覆盖所有实际包
// （否则就成了"列表外的包不检查"的假闸门，红线 F7）。
var productDirs = []string{
	"cmd/guixu",
	"internal/artifact", // 上游取数与官方摘要校验
	"internal/assets",   // viva icons 生成的 Go 源码（图标字节数据）
	"internal/dataroot",
	"internal/engine",
	"internal/environment/aidata", // AI CLI 本机目录清单，只读文件元数据
	"internal/gates",
	"internal/hotkey",
	"internal/ledger",
	"internal/mcp",       // `guixu mcp` 无头 stdio server（只读两工具面）
	"internal/mcpwizard", // 设置 → AI 接入的一键挂接引擎（写客户端自己的配置，先备份）
	"internal/migrate",
	"internal/platform",
	"internal/platform/windows",
	"internal/platform/windows/autostart",
	"internal/platform/windows/filelock",
	"internal/platform/windows/msgwin",
	"internal/platform/windows/procinfo",
	"internal/platform/windows/singleinstance",
	"internal/spec",
	"internal/selfupdate",  // 归墟自更新的执行引擎（计划/下载校验/落位/重启交接）
	"internal/skilllib",    // 内置技能库（go:embed 分发）
	"internal/systemtool",  // 系统工具目录
	"internal/terminalweb", // 内置终端的 Web 资源（go:embed）
	"internal/unpack",      // 解包三道闸（ZipSlip / 炸弹 / 非常规条目）
	"internal/fileshare",   // 局域网快传引擎（HTTP 传输站 + go:embed 访客页）
	"internal/mcp",         // 无头 stdio MCP server（只读两工具）
	"internal/wechat",      // 微信 ClawBot（协议与服务，软件名差异面的例外：它是功能不是托管家）
	"internal/ui",
	"tools/mkicon",
}

// scanProductGoFiles 按固定列表收集 Go 文件，不递归 Walk。
//
// `zz` 前缀是 gates 突变夹具的约定命名空间（withTempFile 里有配对判据），
// 明确跳过；目录不存在 = 那个包还没建，也跳过。
func scanProductGoFiles(t *testing.T) []goFile {
	t.Helper()
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	var out []goFile
	for _, dir := range productDirs {
		full := filepath.Join(root, filepath.FromSlash(dir))
		entries, err := os.ReadDir(full)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "zz") {
				continue
			}
			out = append(out, goFile{
				filepath.ToSlash(filepath.Join(dir, name)),
				filepath.Join(full, name),
			})
		}
	}
	return out
}

// TestProductDirsCoverAllPackages 防止 productDirs 变成假闸门：
// 加了新包却没登记进列表 ⇒ 判红，而不是静默不检查。
func TestProductDirsCoverAllPackages(t *testing.T) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, d := range productDirs {
		listed[d] = true
	}
	// internal/* 一层：每个含 .go 的包目录都必须在列表里。
	entries, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// modules 是 gates 突变夹具的临时目录；当前无产品代码。
		if e.Name() == "modules" || strings.HasPrefix(e.Name(), "zz") {
			continue
		}
		dir := "internal/" + e.Name()
		if listed[dir] {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			continue // 夹具瞬态
		}
		for _, f := range files {
			if strings.HasSuffix(f.Name(), ".go") {
				t.Errorf("包 %s 不在 productDirs 里 —— 差异面判据会漏扫它", dir)
				break
			}
		}
	}
}

// unquote 取字符串字面量的内容。
func unquote(s string) (string, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1], nil
	}
	if len(s) >= 2 && s[0] == '`' && s[len(s)-1] == '`' {
		return s[1 : len(s)-1], nil
	}
	return "", nil
}

// 判据 2：**spec 包不许有业务逻辑** —— 本包只放数据与纯查询。
//
// 判法：解析 AST，本包里不许出现函数定义（有 `FuncDecl`）。
//
// **为什么改成"纯查询"而不是"不许有函数"**：spec 包必然要有查询函数
// （目录怎么查、别名怎么归一），否则上层就得自己读那张表 ⇒ 差异数据就散出去了。
// 所以判据改成查**函数体里有没有控制流**（if/for/switch/select/goto）。
//
// 纯查询 = 只有返回值，没有分支、没有循环。
// 这样"查表"与"做决策"就分开了：查询归 spec，决策归引擎。
//
// **例外**：`registry.go` 是登记与检索的配套（必须有函数才能登记），
// 它不含任何**业务逻辑** —— 只做"存进去 / 取出来 / 排序"。
// 判据因此排除它，但**排除是写明的**，不是"查不到就放过"。
func TestSpecPackageHasNoLogic(t *testing.T) {
	// 允许有函数的文件：只有登记配套
	allowedFuncFiles := map[string]bool{
		"registry.go": true,
	}
	// 允许含控制流的函数：**init 期的索引构造**（建表，不是决策）
	allowedLoopFuncs := map[string]bool{
		"buildIndex":       true,
		"buildPrefixIndex": true,
	}
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for path, file := range pkg.Files {
			base := filepath.Base(path)
			if allowedFuncFiles[base] {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				// **例外**：init 期的索引构造允许有循环。
				// 那不是"决策"，是"建表"—— 查表本身（AliasOf）必须无控制流。
				if allowedLoopFuncs[fn.Name.Name] {
					continue
				}
				// 查函数体里的控制流
				var flow []string
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch n.(type) {
					case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt,
						*ast.SwitchStmt, *ast.TypeSwitchStmt,
						*ast.SelectStmt, *ast.GoStmt:
						flow = append(flow, fmt.Sprintf("%T", n))
					}
					return true
				})
				if len(flow) > 0 {
					t.Errorf("%s: spec 包里的函数 %s 含控制流（业务逻辑不该在 spec）：%v",
						path, fn.Name.Name, flow)
				}
			}
		}
	}
}

// 判据 3：**方言行数有上限** —— 超限即红。
//
// 旧实现那条 `cargo xtask check` 的 dialect 闸在 Go 侧的对应物。
// 口径同旧实现：spec 字面量不计，只计 logic 文件。
func TestDialectBudget(t *testing.T) {
	// 现在还没有模块目录（机主尚未逐条给功能），有的话才查。
	modulesDir := filepath.Join(repoRoot, "internal", "modules")
	if _, err := os.Stat(modulesDir); err != nil {
		t.Skip("还没有 internal/modules 目录，无方言可查")
	}
	entries, err := os.ReadDir(modulesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// gates 的突变验证会造 internal/modules/zzmutant/logic.go（故意超长），
		// 跑完删掉。包间并发时本判据会扫到它 ⇒ 假红。
		// zz 是约定夹具命名空间（withTempFile 有配对判据），明确跳过。
		if strings.HasPrefix(e.Name(), "zz") {
			continue
		}
		modFile := filepath.Join(modulesDir, e.Name(), "logic.go")
		text, err := os.ReadFile(modFile)
		if err != nil {
			continue // 该模块没有 logic.go
		}
		n := len(strings.Split(strings.TrimRight(string(text), "\n"), "\n"))
		if n > dialectCap {
			t.Errorf("模块 %s 的方言 %d 行，超预算 %d 行", e.Name(), n, dialectCap)
		}
	}
}

// 判据 4：**registry 是目录单源** —— 每个 Spec 必须有且只有一个目录条目。
//
// 这条对应旧实现`registry.rs` 的 `CatalogEntry` 单源：首页列表、搜索、导航
// 三处共用一份，避免三处不同步。
func TestEverySpecHasExactlyOneCatalogEntry(t *testing.T) {
	for _, e := range All() {
		entries := CatalogFor(e.ID)
		if len(entries) != 1 {
			t.Errorf("%s: 目录条目数=%d，期望恰好 1", e.ID, len(entries))
		}
	}
}
