package mcpwizard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepointPath(t *testing.T) {
	id := filepath.Join(`C:\`, "root", "versions", "sculta")
	act := filepath.Join(id, "0.4.8")
	cases := []struct {
		name, in string
		want     string
		changed  bool
	}{
		{"旧版改指", `C:\root\versions\sculta\0.4.7\sculta-mcp.exe`, `C:\root\versions\sculta\0.4.8\sculta-mcp.exe`, true},
		{"正斜杠风格保留", "C:/root/versions/sculta/0.4.7/sculta-mcp.exe", "C:/root/versions/sculta/0.4.8/sculta-mcp.exe", true},
		{"已生效不动", `C:\root\versions\sculta\0.4.8\a.exe`, `C:\root\versions\sculta\0.4.8\a.exe`, false},
		{"大小写不同前缀也认", `c:\ROOT\versions\sculta\0.4.7\x.exe`, `C:\root\versions\sculta\0.4.8\x.exe`, true},
		{"别家不碰", `C:\root\versions\other\0.4.7\x.exe`, `C:\root\versions\other\0.4.7\x.exe`, false},
		{"裸命令不碰", "sculta-mcp.exe", "sculta-mcp.exe", false},
		{"只到软件目录不碰", `C:\root\versions\sculta\x.exe`, `C:\root\versions\sculta\x.exe`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ch := repointPath(c.in, id, act)
			if ch != c.changed {
				t.Fatalf("changed=%v 期望 %v", ch, c.changed)
			}
			if ch && filepath.Clean(got) != filepath.Clean(c.want) {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestRepointVersionsJSON(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, "mcp.json")
	orig := `{
  "theme": "dark",
  "mcpServers": {
    "sculta": {
      "command": "C:\\root\\versions\\sculta\\0.4.7\\sculta-mcp.exe",
      "args": ["--data", "C:\\root\\versions\\sculta\\0.4.7\\cfg"]
    },
    "other": { "command": "C:\\elsewhere\\x.exe" }
  }
}
`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	id := filepath.Join(`C:\`, "root", "versions", "sculta")
	act := filepath.Join(id, "0.4.8")
	out := RepointVersions(id, act)
	if len(out) != 1 || out[0].Server != "sculta" {
		t.Fatalf("应改写 sculta 一枚，得 %+v", out)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	if !strings.Contains(s, `0.4.8\\sculta-mcp.exe`) || !strings.Contains(s, `0.4.8\\cfg`) {
		t.Fatalf("command/args 没都改到：%s", s)
	}
	if strings.Contains(s, "0.4.7") {
		t.Fatalf("旧版残留：%s", s)
	}
	if !strings.Contains(s, `"theme": "dark"`) || !strings.Contains(s, `C:\\elsewhere\\x.exe`) {
		t.Fatalf("别人的键/条目被动了：%s", s)
	}
	if _, err := os.Stat(path + backupExt); err != nil {
		t.Fatal("没留 .guixu-bak 备份")
	}
	// 幂等：再跑一次没得改。
	if again := RepointVersions(id, act); len(again) != 0 {
		t.Fatalf("重复改指应空手而归：%+v", again)
	}
}

func TestRepointVersionsJSONCommentsSkipped(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, "mcp.json")
	orig := "{\n  // 机主注释\n  \"mcpServers\": { \"sculta\": { \"command\": \"C:\\\\root\\\\versions\\\\sculta\\\\0.4.7\\\\s.exe\" } }\n}\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	id := filepath.Join(`C:\`, "root", "versions", "sculta")
	if out := RepointVersions(id, filepath.Join(id, "0.4.8")); len(out) != 0 {
		t.Fatalf("含注释的 JSON 档必须拒改：%+v", out)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "机主注释") {
		t.Fatal("原档被动了")
	}
}

func TestRepointVersionsTOML(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, "config.toml")
	orig := `# 机主的档
[mcp_servers.sculta]
command = "C:\\root\\versions\\sculta\\0.4.7\\sculta-mcp.exe"
args = ["--data", "C:\\root\\versions\\sculta\\0.4.7\\cfg"]

[mcp_servers.other]
command = "C:\\root\\versions\\other\\1.0\\o.exe"
`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	id := filepath.Join(`C:\`, "root", "versions", "sculta")
	out := RepointVersions(id, filepath.Join(id, "0.4.8"))
	if len(out) != 1 || out[0].Server != "sculta" {
		t.Fatalf("应改写 sculta：%+v", out)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	if !strings.Contains(s, `0.4.8\\sculta-mcp.exe`) || !strings.Contains(s, `0.4.8\\cfg`) {
		t.Fatalf("command/args 没都改到：%s", s)
	}
	if !strings.Contains(s, "# 机主的档") || !strings.Contains(s, `other\\1.0\\o.exe`) {
		t.Fatalf("注释或别家条目被动了：%s", s)
	}
	if out := RepointVersions(id, filepath.Join(id, "0.4.8")); len(out) != 0 {
		t.Fatalf("幂等失败：%+v", out)
	}
}
