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

func TestSkillInstallUninstall(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir) // claude 的 env 通道 → skills 在 <dir>/skills
	note, err := InstallSkill("claude")
	if err != nil || note != "已安装" {
		t.Fatalf("安装失败：%s %v", note, err)
	}
	if note, err = InstallSkill("claude"); err != nil || note != "已安装（无变化）" {
		t.Fatalf("幂等失败：%s %v", note, err)
	}
	roots := ScanSkills()
	var found bool
	for _, r := range roots {
		if r.ClientID == "claude" {
			found = r.Exists && len(r.Skills) == 1 && r.Skills[0].Ours && r.Skills[0].Valid
		}
	}
	if !found {
		t.Fatal("扫描没认出归墟技能")
	}
	// 同名非归墟档：拒绝覆盖、拒绝删除。
	other := filepath.Join(dir, "skills", "mine")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("# 机主手写的\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Attach("claude", `C:\g.exe`); err != nil {
		t.Fatal(err)
	}
	roots = ScanSkills()
	for _, r := range roots {
		if r.ClientID != "claude" {
			continue
		}
		for _, sk := range r.Skills {
			if sk.Name == "mine" && (sk.Ours || sk.Desc != "# 机主手写的" && sk.Desc != "") {
				t.Fatalf("机主档被误判：%+v", sk)
			}
		}
	}
	if note, err = UninstallSkill("claude"); err != nil || note != "已卸载" {
		t.Fatalf("卸载失败：%s %v", note, err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("卸载只删归墟档，机主技能目录不许碰")
	}
}
