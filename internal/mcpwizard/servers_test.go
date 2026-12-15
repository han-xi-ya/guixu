package mcpwizard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseServersJSON(t *testing.T) {
	data := []byte("{\n  \"mcpServers\": {\n" +
		"    \"everything\": {\"command\": \"npx\", \"args\": [\"-y\", \"@mcp/everything\"], \"env\": {\"K\": \"secret\"}},\n" +
		"    \"remote\": {\"url\": \"https://example.com/mcp\", \"headers\": {\"A\": \"b\"}},\n" +
		"    \"broken\": \"不是对象\",\n" +
		"    \"guixu\": {\"command\": \"C:/x/guixu.exe\", \"args\": [\"mcp\"]}\n" +
		"  },\n  \"projects\": {}\n}")
	got := parseServersJSON(data)
	if len(got) != 3 {
		t.Fatalf("坏条目应跳过，得 %v", got)
	}
	by := map[string]rawServer{}
	for _, r := range got {
		by[r.Name] = r
	}
	if by["everything"].Args != "-y @mcp/everything" || !by["everything"].HasEnv {
		t.Errorf("everything 解析错：%+v", by["everything"])
	}
	if by["remote"].URL == "" || !by["remote"].HasEnv {
		t.Errorf("remote 解析错：%+v", by["remote"])
	}
	if got[0].Name != "everything" || got[2].Name != "remote" {
		// guixu < everything < remote 按名排序
		names := []string{got[0].Name, got[1].Name, got[2].Name}
		t.Errorf("输出必须按名定序：%v", names)
	}
	// 无 mcpServers / 坏档：给空不炸
	if parseServersJSON([]byte(`{"a":1}`)) != nil || parseServersJSON([]byte(`{坏`)) != nil {
		t.Error("无档/坏档必须给空")
	}
}

func TestParseServersTOML(t *testing.T) {
	data := []byte("# 注释\n" +
		"[mcp_servers.hanxi]\ncommand = 'C:/x/hanxi.exe'\nargs = [\"mcp\", \"--stdio\"]\n\n" +
		"[mcp_servers.\"dotted.name\"]\nurl = \"http://127.0.0.1:9/mcp\"\nenv = { K = \"v\" }\n\n" +
		"[shell_command]\ncommand = \"不该看见我\"\n")
	got := parseServersTOML(data)
	if len(got) != 2 {
		t.Fatalf("非 mcp_servers 段必须无视：%+v", got)
	}
	if got[0].Name != "hanxi" || got[0].Command != "C:/x/hanxi.exe" || got[0].Args != "mcp --stdio" {
		t.Errorf("hanxi 解析错：%+v", got[0])
	}
	if got[1].Name != "dotted.name" || got[1].URL == "" || !got[1].HasEnv {
		t.Errorf("dotted.name 解析错：%+v", got[1])
	}
}

func TestScanServersAggregation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, ".omp", "agent"))
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".omp", "agent"), 0o700); err != nil {
		t.Fatal(err)
	}
	claude := `{"mcpServers":{"guixu":{"command":"C:/x/guixu.exe","args":["mcp"]},"everything":{"command":"npx","args":["-y","@mcp/everything"]}}}`
	codex := "[mcp_servers.guixu]\ncommand = \"C:/x/guixu.exe\"\nargs = [\"mcp\"]\n"
	omp := `{"mcpServers":{"guixu":{"command":"C:/x/guixu.exe","args":["mcp"]}}}`
	write := func(p, s string) {
		if err := os.WriteFile(filepath.Join(home, filepath.FromSlash(p)), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".claude.json", claude)
	write(".codex/config.toml", codex)
	write(".omp/agent/mcp.json", omp)

	got := scanServers(home)
	if len(got) != 2 {
		t.Fatalf("应聚合出 2 枚：%+v", got)
	}
	g := got[0]
	if g.Name != ServerName {
		t.Fatalf("自家必须置顶，得 %q", g.Name)
	}
	if len(g.Clients) != 3 {
		t.Errorf("guixu 应记 3 家登记方：%v", g.Clients)
	}
	if got[1].Name != "everything" || len(got[1].Clients) != 1 {
		t.Errorf("everything 聚合错：%+v", got[1])
	}
}

func TestCommandFound(t *testing.T) {
	if !commandFound("cmd") { // Windows 系统自带，PATH 必中
		t.Error("裸系统命令应判存在")
	}
	if commandFound("no-such-anything-xyz") {
		t.Error("不存在的命令必须判假")
	}
	f := filepath.Join(t.TempDir(), "thing.exe")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !commandFound(filepath.ToSlash(f)) {
		t.Error("绝对路径存在应判真")
	}
	if commandFound("") {
		t.Error("空 command 不算存在")
	}
}

// ClientServers 是台账的正向转置：按客户端列它登记的条目，
// 与 ScanServers（按服务列登记方）同一份解析、同一份 found 判定。
func TestClientServersTranspose(t *testing.T) {
	home := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".claude.json", `{"mcpServers":{"guixu":{"command":"x","args":["mcp"]},"ghost":{"command":"E:/no/such.exe"}}}`)
	write(".codex/config.toml", "[mcp_servers.guixu]\ncommand = \"x\"\nargs = [\"mcp\"]\n[mcp_servers.remote]\nurl = \"https://example/mcp\"\n")

	byClient := clientServersAt(home)
	claude, codex := byClient["claude"], byClient["codex"]
	if len(claude) != 2 || claude[0].Name != "ghost" || claude[1].Name != "guixu" {
		t.Fatalf("claude 清单不对（要按名排序）：%+v", claude)
	}
	if claude[0].Found {
		t.Error("不存在的 command 必须 found=false")
	}
	if len(codex) != 2 {
		t.Fatalf("codex 清单不对：%+v", codex)
	}
	for _, s := range codex {
		if s.URL != "" && s.Found {
			t.Error("远程型不判本机程序")
		}
		if len(s.Clients) != 1 || s.Clients[0] != "Codex" {
			t.Errorf("登记方只该有本客户端自己：%+v", s.Clients)
		}
	}
	// 未建档客户端 = 空表，不 panic。
	if got := byClient["nope"]; got != nil {
		t.Errorf("未建档客户端应空：%v", got)
	}
	// 转置一致性：台账里 guixu 的登记方数 = 列出 guixu 的客户端数。
	var n int
	for _, rows := range byClient {
		for _, s := range rows {
			if s.Name == "guixu" {
				n++
			}
		}
	}
	for _, s := range scanServers(home) {
		if s.Name == "guixu" && len(s.Clients) != n {
			t.Fatalf("转置对不上：台账 %v 家，逐家清单 %d 处", s.Clients, n)
		}
	}
}
