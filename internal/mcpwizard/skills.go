package mcpwizard

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"guixu/internal/environment/detect"
)

// 技能（skills）侧：只做管理与查看——扫描各客户端已装技能、就地预览。
// 不自装"归墟说明书"技能：MCP 接上后工具清单与用法由 tools/list 自带
// （机主裁定 2026-12-12，重复建档只会过时）。目录约定：
// claude=~/.claude/skills、codex=~/.codex/skills、cursor=~/.cursor/skills、
// omp=~/.omp/skills（agent 的兄弟目录；omp 的 mcp.json 路径是实测的，
// skills 位按同族惯例推导，面板如实标注"推导"）。

// Skill 是扫到的一枚技能档案。
type Skill struct {
	Name   string // 目录名（约定即技能名）
	Desc   string // SKILL.md frontmatter 的 description（读不到留空）
	Path   string // 技能目录
	Valid  bool   // 有可读的 SKILL.md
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

// ReadSkillMD 读技能正文供面板预览：只认 .md 主档，超 8 KiB 截断并说明
// （预览是给人扫一眼的，不是分页器）。
func ReadSkillMD(dir string) (string, error) {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			const lim = 8 << 10
			text := string(data)
			if len(text) > lim {
				text = text[:lim] + "\n…（预览截断，全文在磁盘原档）"
			}
			return text, nil
		}
	}
	return "", fmt.Errorf("%s 里没有可读的 SKILL.md", dir)
}

// ParentExists 给面板判断"客户端在但技能目录还没建"的场景。
func ParentExists(path string) bool {
	fi, err := os.Stat(filepath.Dir(path))
	return err == nil && fi.IsDir()
}
