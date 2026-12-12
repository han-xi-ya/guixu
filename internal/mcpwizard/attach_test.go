package mcpwizard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// env 造一个"假装装在 home 里"的客户端环境：dirEnv 指到临时目录。
func tEnv(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	t.Setenv("CODEX_HOME", dir)
}

func TestAttachJSONSurgical(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, ".claude.json")
	// 原档：别人的键 + 别的 server + 四空格缩进，必须原样保留。
	orig := "{\n    \"theme\": \"dark\",\n    \"mcpServers\": {\n        \"other\": {\n            \"command\": \"x\"\n        }\n    }\n}\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := `C:\Tools\guixu\guixu.exe`
	note, err := Attach("claude", exe)
	if err != nil {
		t.Fatalf("接入失败：%v", err)
	}
	if !strings.Contains(note, "备份") {
		t.Fatalf("首次接入话术要提备份：%s", note)
	}
	if _, err := os.Stat(path + backupExt); err != nil {
		t.Fatal("没留 .guixu-bak 备份")
	}
	data, _ := os.ReadFile(path)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("写坏了 JSON：%v", err)
	}
	if string(top["theme"]) != `"dark"` {
		t.Fatal("别人的顶层键被弄丢")
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(top["mcpServers"], &servers); err != nil {
		t.Fatal(err)
	}
	if _, ok := servers["other"]; !ok {
		t.Fatal("别人的 server 条目被弄丢")
	}
	if !strings.Contains(string(data), "    \"guixu\"") {
		t.Fatal("没沿用原档缩进")
	}
	// 幂等：再点一次 = 无变化。
	note2, err := Attach("claude", exe)
	if err != nil {
		t.Fatal(err)
	}
	if note2 != "已接入（无变化）" {
		t.Fatalf("幂等失败：%s", note2)
	}
	// 换 exe 路径 → 更新条目。
	if _, err := Attach("claude", `D:\new\guixu.exe`); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "D:/new/guixu.exe") {
		t.Fatal("换路径没更新（且要正斜杠）")
	}
}

func TestAttachJSONRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, ".claude.json")
	if err := os.WriteFile(path, []byte("{ oops not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Attach("claude", "C:\\g.exe"); err == nil {
		t.Fatal("坏档必须拒写")
	}
	if data, _ := os.ReadFile(path); string(data) != "{ oops not json" {
		t.Fatal("拒写就不许碰原档")
	}
}

func TestAttachTOMLSentinel(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("model = \"gpt\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := `C:\Tools\guixu.exe`
	if _, err := Attach("codex", exe); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	if !strings.Contains(text, "model = \"gpt\"") || !strings.Contains(text, tomlSentinelStart) || !strings.Contains(text, "[mcp_servers.guixu]") {
		t.Fatalf("哨兵块没追加对：\n%s", text)
	}
	// 幂等 + 更新：换 exe 后旧块被原地替换，不叠第二块。
	if _, err := Attach("codex", exe); err != nil {
		t.Fatal(err)
	}
	if _, err := Attach("codex", `D:\x\guixu.exe`); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if n := strings.Count(string(data), tomlSentinelStart); n != 1 {
		t.Fatalf("哨兵块出现 %d 次，应恰好 1 次", n)
	}
}

func TestDetectFailClosed(t *testing.T) {
	dir := t.TempDir()
	ghost := filepath.Join(dir, "nope")
	t.Setenv("CLAUDE_CONFIG_DIR", ghost)
	st := Detect(`C:\g.exe`)
	for _, one := range st {
		if one.ID == "claude" {
			if one.Found {
				t.Fatal("目录不存在必须报未检测到")
			}
			if _, err := Attach("claude", `C:\g.exe`); err == nil {
				t.Fatal("未检测到还硬写 = 凭空造目录，禁止")
			}
			return
		}
	}
	t.Fatal("Detect 少了 claude 档")
}

func TestSkillScanAndPreview(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "skills", "pdf-tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills", ".system"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "pdf-tools", "SKILL.md"),
		[]byte("---\nname: pdf-tools\ndescription: 处理 PDF 的技能。\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, r := range ScanSkills() {
		if r.ClientID != "claude" {
			continue
		}
		if !r.Exists || len(r.Skills) != 1 || r.Skills[0].Name != "pdf-tools" {
			t.Fatalf("扫描不对（隐藏目录要过滤）：%+v", r.Skills)
		}
		if r.Skills[0].Desc != "处理 PDF 的技能。" {
			t.Fatalf("frontmatter 没抠到 description：%q", r.Skills[0].Desc)
		}
		text, err := ReadSkillMD(r.Skills[0].Path)
		if err != nil || !strings.Contains(text, "正文") {
			t.Fatalf("预览读不到正文：%q %v", text, err)
		}
		return
	}
	t.Fatal("没扫到 claude 技能根")
}
