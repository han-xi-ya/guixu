package mcpwizard

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"guixu/internal/environment/detect"
	"guixu/internal/mcp"
)

// 技能（skills）侧：管理各 AI 客户端的本地技能目录——扫描已装技能，
// 并把"归墟怎么用"这枚技能一键装进/摘出客户端。目录约定：
// claude=~/.claude/skills、codex=~/.codex/skills、cursor=~/.cursor/skills、
// omp=~/.omp/skills（agent 的兄弟目录；omp 的 mcp.json 路径是实测的，
// skills 位按同族惯例推导，面板如实标注"推导"）。

// Skill 是扫到的一枚技能档案。
type Skill struct {
	Name   string // 目录名（约定即技能名）
	Desc   string // SKILL.md frontmatter 的 description（读不到留空）
	Path   string // 技能目录
	Valid  bool   // 有可读的 SKILL.md
	Ours   bool   // SKILL.md 带归墟哨兵（是"归墟使用技能"本体）
	Client string // 所属客户端 ID
}

// SkillRoot 是一档客户端的技能目录现场。
type SkillRoot struct {
	ClientID   string
	ClientName string
	Path       string
	Exists     bool
	Derived    bool // true = 路径按惯例推导（非客户端官方实测位）
	Skills     []Skill
}

// skillDir 推导各客户端技能目录；claude 的 dir 是 home 本身，单独走
// .claude/skills；omp 的 dir 是 <root>/agent，技能在 <root>/skills。
func skillDir(c clientSpec, home, dir string) (path string, derived bool) {
	switch c.ID {
	case "claude":
		if env := os.Getenv(c.dirEnv); env != "" {
			return filepath.Join(env, "skills"), false
		}
		return filepath.Join(home, ".claude", "skills"), false
	case detect.ToolOmp:
		return filepath.Join(filepath.Dir(dir), "skills"), true
	default:
		return filepath.Join(dir, "skills"), false
	}
}

// ScanSkills 扫全部建档客户端的技能目录。
func ScanSkills() []SkillRoot {
	home, _ := os.UserHomeDir()
	out := make([]SkillRoot, 0, len(clientSpecs))
	for _, c := range clientSpecs {
		dir, cfgPath := resolve(c, home, os.Getenv)
		_ = cfgPath
		root := SkillRoot{ClientID: c.ID, ClientName: c.Name}
		if dir != "" {
			root.Path, root.Derived = skillDir(c, home, dir)
			if entries, err := os.ReadDir(root.Path); err == nil {
				root.Exists = true
				for _, e := range entries {
					// 隐藏目录（.system 等）是客户端自己的账，不算技能。
					if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
						continue
					}
					sk := Skill{Name: e.Name(), Path: filepath.Join(root.Path, e.Name()), Client: c.ID}
					if md, err := os.ReadFile(filepath.Join(sk.Path, "SKILL.md")); err == nil {
						sk.Valid = true
						sk.Desc = skillDesc(md)
						sk.Ours = bytes.Contains(md, []byte(oursSentinel))
					}
					root.Skills = append(root.Skills, sk)
				}
				sort.Slice(root.Skills, func(i, j int) bool { return root.Skills[i].Name < root.Skills[j].Name })
			}
		}
		out = append(out, root)
	}
	return out
}

// skillDesc 从 SKILL.md 抠一句人话：frontmatter 的 description 优先，
// 退而求其次取首个正文行。
func skillDesc(md []byte) string {
	text := strings.ReplaceAll(string(md), "\r\n", "\n")
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---"); end >= 0 {
			for _, line := range strings.Split(text[4:4+end], "\n") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(line), "description:"); ok {
					return strings.Trim(strings.TrimSpace(v), `"'`)
				}
			}
		}
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "---") {
			return line
		}
	}
	return ""
}

// oursSentinel 钉在生成的 SKILL.md 里：卸载只认带哨兵的档，
// 机主自己写的同名技能绝不误删。
const oursSentinel = "<!-- guixu:skill:sentinel -->"

// guixuSkillDoc 是"归墟使用技能"本体：教客户端的 agent 怎么调 guixu 的
// MCP 工具面（与 internal/mcp 的注册同源，改工具面必须同步这里）。
func guixuSkillDoc() string {
	var b strings.Builder
	b.WriteString("---\nname: guixu\ndescription: 归墟 guixu 工具箱的 MCP 接入：查询/探测/查杀三类工具与双保险闸的用法与安全约定。\n---\n\n")
	b.WriteString("# 归墟 guixu（MCP 工具面）\n\n" + oursSentinel + "\n\n")
	b.WriteString("归墟以 stdio MCP 服务提供以下工具（`guixu.exe mcp` 拉起，工具面与版本以归墟「设置 → AI 接入」为准）：\n\n")
	for _, t := range mcp.Surface() {
		fmt.Fprintf(&b, "- `%s`（%s）：%s\n", t.Name, t.Risk, t.Desc)
	}
	b.WriteString("\n安全约定：查询类严格只读；扫描类仅可达性探测，属出网动作；" +
		"portkill 二段式默认全关——需机主在归墟数据根 state/mcp-access.json 写 {\"portkill\": true} 才放行，" +
		"放行后 prepare 只发 120 秒一次性令牌，execute 复核 pid/路径/启动时间三指纹才结束进程，" +
		"系统关键进程与归墟自身永久拒杀。\n")
	return b.String()
}

// InstallSkill 把归墟使用技能装进指定客户端；等价内容已在 = 无变化。
func InstallSkill(id string) (string, error) {
	root, err := skillRootFor(id)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root.Path, ServerName)
	doc := guixuSkillDoc()
	if md, err := os.ReadFile(filepath.Join(dir, "SKILL.md")); err == nil {
		if string(md) == doc {
			return "已安装（无变化）", nil
		}
		if !bytes.Contains(md, []byte(oursSentinel)) {
			return "", fmt.Errorf("%s 已有同名技能且不是归墟生成的——不敢覆盖，请人工处置", dir)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"+backupExt), md, 0o600); err != nil {
			return "", fmt.Errorf("备份旧档失败：%w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o600); err != nil {
			return "", err
		}
		return "已更新（旧档已备份）", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("建技能目录失败：%w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o600); err != nil {
		return "", err
	}
	return "已安装", nil
}

// UninstallSkill 摘除归墟使用技能：只删带哨兵的档与空目录。
func UninstallSkill(id string) (string, error) {
	root, err := skillRootFor(id)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root.Path, ServerName)
	md, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	switch {
	case os.IsNotExist(err):
		return "本来未安装（无变化）", nil
	case err != nil:
		return "", fmt.Errorf("读技能档失败：%w", err)
	}
	if !bytes.Contains(md, []byte(oursSentinel)) {
		return "", fmt.Errorf("%s 不是归墟生成的技能——拒绝删除", dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("删除失败：%w", err)
	}
	return "已卸载", nil
}

func skillRootFor(id string) (SkillRoot, error) {
	for _, r := range ScanSkills() {
		if r.ClientID == id {
			if !r.Exists && !parentExists(r.Path) {
				return r, fmt.Errorf("未检测到 %s——不凭空创建技能目录，请先接入或手动建目录", r.ClientName)
			}
			return r, nil
		}
	}
	return SkillRoot{}, errUnknownClient(id)
}

func parentExists(path string) bool {
	fi, err := os.Stat(filepath.Dir(path))
	return err == nil && fi.IsDir()
}

// ReadSkillMD 读技能正文供面板预览：只认 .md 主档，超 8 KiB 截断并说明
// （预览是给人扫一眼的，不是分页器）。
func ReadSkillMD(dir string) (string, error) {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			const cap = 8 << 10
			text := string(data)
			if len(text) > cap {
				text = text[:cap] + "\n…（预览截断，全文在磁盘原档）"
			}
			return text, nil
		}
	}
	return "", fmt.Errorf("%s 里没有可读的 SKILL.md", dir)
}
