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
	if !strings.Contains(text, "model = \"gpt\"") || !strings.Contains(text, sentinelStart(ServerName)) || !strings.Contains(text, "[mcp_servers.guixu]") {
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
	if n := strings.Count(string(data), sentinelStart(ServerName)); n != 1 {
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

// 泛化后的核心新行为：任意一枚服务（键名/参数由调用方给）都能挂/摘，
// 且与 guixu 自家条目互不干扰（同档共存、幂等、按 command+args 判等价）。
func TestAttachServerGeneric(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	sv := ServerSpec{Name: "sculta", Args: []string{"mcp"}}
	exe := `E:\data\versions\sculta\0.4.7\sculta-mcp.exe`

	// JSON 档：与 guixu 同档共存。
	cpath := filepath.Join(dir, ".claude.json")
	if _, err := Attach("claude", `C:\g.exe`); err != nil {
		t.Fatal(err)
	}
	if _, err := AttachServer("claude", sv, exe); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(cpath)
	var top map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("写坏 JSON：%v", err)
	}
	servers := top["mcpServers"]
	if _, ok := servers["guixu"]; !ok {
		t.Fatal("guixu 条目被弄丢")
	}
	if _, ok := servers["sculta"]; !ok {
		t.Fatal("sculta 条目没写进去")
	}
	// 幂等 + 等价判据看 args：换参数必须更新而非报"无变化"。
	if n, _ := AttachServer("claude", sv, exe); n != "已接入（无变化）" {
		t.Fatalf("幂等失败：%s", n)
	}
	if n, _ := AttachServer("claude", ServerSpec{Name: "sculta"}, exe); n == "已接入（无变化）" {
		t.Fatal("args 变了还判等价 = 等价判据没看 args")
	}
	// 摘 sculta，guixu 必须原样。
	if n, _ := DetachServer("claude", sv, exe); n != "已取消接入（原文件已备份）" {
		t.Fatalf("摘除话术不对：%s", n)
	}
	data, _ = os.ReadFile(cpath)
	// 字节级铁证（不依赖 unmarshal 进复用 map 的语义）：摘净后文件里不该再有 sculta。
	if strings.Contains(string(data), "sculta") {
		t.Fatalf("claude 没摘净：\n%s", string(data))
	}
	var after map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	if _, ok := after["mcpServers"]["guixu"]; !ok {
		t.Fatal("摘 sculta 伤了 guixu")
	}

	// TOML 档：哨兵块按服务名分块，guixu 旧拼写不受影响。
	tpath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(tpath, []byte("model = \"gpt\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Attach("codex", `C:\g.exe`); err != nil {
		t.Fatal(err)
	}
	if _, err := AttachServer("codex", sv, exe); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(tpath)
	s := string(text)
	if !strings.Contains(s, "[mcp_servers.sculta]") || !strings.Contains(s, sentinelStart("sculta")) {
		t.Fatalf("sculta 哨兵块没写对：\n%s", s)
	}
	if !strings.Contains(s, "[mcp_servers.guixu]") || !strings.Contains(s, sentinelStart(ServerName)) {
		t.Fatal("guixu 块被伤到")
	}
	if _, err := DetachServer("codex", sv, exe); err != nil {
		t.Fatal(err)
	}
	text, _ = os.ReadFile(tpath)
	if strings.Contains(string(text), "sculta") {
		t.Fatal("TOML 没摘干净")
	}
	if !strings.Contains(string(text), "[mcp_servers.guixu]") {
		t.Fatal("TOML 摘 sculta 伤了 guixu")
	}
}

// Inspect 报某枚服务在各客户端的现场（托管页逐行呈现用）。
func TestInspectGeneric(t *testing.T) {
	dir := t.TempDir()
	tEnv(t, dir)
	sv := ServerSpec{Name: "sculta"}
	exe := `E:\v\sculta-mcp.exe`
	if _, err := AttachServer("claude", sv, exe); err != nil {
		t.Fatal(err)
	}
	found, attached, path, err := Inspect("claude", sv, exe)
	if err != nil || !found || !attached {
		t.Fatalf("现场不对：%v %v %v %v", found, attached, path, err)
	}
	if _, attached2, _, _ := Inspect("codex", sv, exe); attached2 {
		t.Fatal("codex 没接却报已接入")
	}
	if _, _, _, err := Inspect("nope", sv, exe); err == nil {
		t.Fatal("未建档客户端必须报错")
	}
}
