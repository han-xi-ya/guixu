package mcp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStdoutIsProtocolChannelOnly 守包规 2：本包非测试代码不得引用 os.Stdout——
// stdout 整条都是 JSON-RPC 通道，任何旁写都会把协议帧搅成垃圾
// （hanxi mcp.go 同款静态守卫）。日志与错误输出一律 stderr。
func TestStdoutIsProtocolChannelOnly(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读包目录失败：%v", err)
	}
	checked := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatalf("读 %s 失败：%v", name, err)
		}
		// 解析到语法树再查引用（"os.Stdout" 出现在散文注释里不算旁写）。
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Errorf("%s 解析失败：%v", name, err)
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "os" && sel.Sel.Name == "Stdout" {
					t.Errorf("%s 引用了 os.Stdout（stdout 只许走协议通道）", name)
				}
			}
			return true
		})
		checked++
	}
	if checked < 4 {
		t.Fatalf("只扫了 %d 个源文件，包目录不对", checked)
	}
}

// TestSyscallContainmentIntact 守地基判据在本包的投影：internal/mcp 不许直接
// import golang.org/x/sys/windows——邻接表原语只能经 lanneighbor 拿。
func TestSyscallContainmentIntact(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读包目录失败：%v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", name, err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"golang.org/x/sys/windows"` {
				t.Errorf("%s 直接 import 了 windows 原语（ syscall 只许在 internal/platform 内）", name)
			}
		}
	}
}
