// Package skilllib 是归墟的内置技能库：SKILL.md 目录随 exe 分发（同
// TaskbarTB.exe 的 go:embed 路子），由「设置 → AI 接入 → Skills 管理」
// 装进各 AI 客户端的技能目录。
//
// 库的规矩：
//   - 一枚技能 = skills/<名字>/ 目录，必须含 SKILL.md；子目录/附属文件随带。
//   - frontmatter 可声明 requires-mcp: true——正文靠归墟 MCP 工具干活；
//     面板据此提示搭配关系，安装时可代机主先补齐 MCP 接入。
//   - 内容哈希 = 全部文件（路径排序 + 字节）的 SHA-256：装过没装过、
//     上游有没有新版、机主有没有改过，全靠哈希对账，不靠版本号嘴说。
//   - 落地目录写 .guixu.json 清单（名字/哈希/时间）：卸载与更新只认
//     自家清单；机主手改过的技能（内容哈希 ≠ 清单哈希）拒覆盖拒删除。
package skilllib

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed all:skills
var skillsFS embed.FS

// manifestName 是落地技能目录里的归墟清单（点前缀让客户端扫描器无视）。
const manifestName = ".guixu.json"

// Skill 是库里的一枚内置技能。
type Skill struct {
	Name        string
	Desc        string
	Hash        string
	Files       int
	RequiresMCP bool // frontmatter requires-mcp: true——与归墟 MCP 成套才顺手
}

// List 扫内置库（只认含 SKILL.md 的一级子目录）。
func List() []Skill {
	entries, err := fs.ReadDir(skillsFS, "skills")
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		md, err := skillsFS.ReadFile("skills/" + e.Name() + "/SKILL.md")
		if err != nil {
			continue
		}
		hash, n, err := hashFS("skills/"+e.Name(), skillsFS)
		if err != nil {
			continue
		}
		out = append(out, Skill{
			Name:        e.Name(),
			Desc:        frontField(md, "description"),
			RequiresMCP: isTrueish(frontField(md, "requires-mcp")),
			Hash:        hash,
			Files:       n,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// State 是某枚库技能在某个客户端技能目录里的现场。
type State struct {
	Installed bool
	Updatable bool // 库里版本比装着的版本新
	Modified  bool // 落地内容与清单不符（机主手改过）
	Path      string
}

// Check 对账一枚技能在 clientRoot 的落地状态。
func Check(s Skill, clientRoot string) State {
	dir := filepath.Join(clientRoot, s.Name)
	st := State{Path: dir}
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return st // 没清单 = 没装过（或机主自己的同名目录，不算我们的）
	}
	var m struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.Hash == "" {
		st.Installed = true
		st.Modified = true // 清单坏了也认"装过但动过"，保护性拒写
		return st
	}
	st.Installed = true
	live, _, err := hashDir(dir)
	if err != nil {
		st.Modified = true
		return st
	}
	if live != m.Hash {
		st.Modified = true // 落地被手改：更新与卸载都要机主先表态
	}
	st.Updatable = live == m.Hash && m.Hash != s.Hash
	return st
}

// Install 把一枚库技能装进 clientRoot。
func Install(name, clientRoot string) (string, error) {
	sk, err := find(name)
	if err != nil {
		return "", err
	}
	src := "skills/" + name
	var files []skillFile
	err = fs.WalkDir(skillsFS, src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := skillsFS.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, skillFile{strings.TrimPrefix(p, src+"/"), b})
		return nil
	})
	if err != nil {
		return "", err
	}
	return install(name, sk.Hash, files, clientRoot)
}

type skillFile struct {
	rel string
	b   []byte
}

// install 是落盘内核：embed 库与测试临时目录同走这条路。
// 幂等；机主手改过的落地目录拒覆盖。
func install(name, hash string, files []skillFile, clientRoot string) (string, error) {
	st := Check(Skill{Name: name, Hash: hash}, clientRoot)
	if st.Modified {
		return "", fmt.Errorf("%s 在客户端里被手改过——归墟不覆盖，请先人工处置", name)
	}
	if st.Installed && !st.Updatable {
		return "已安装（无变化）", nil
	}
	dst := filepath.Join(clientRoot, name)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return "", err
	}
	for _, f := range files {
		target := filepath.Join(dst, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(target, f.b, 0o600); err != nil {
			return "", err
		}
	}
	m, _ := json.MarshalIndent(struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
		Src  string `json:"source"`
	}{name, hash, "guixu"}, "", "  ")
	if err := os.WriteFile(filepath.Join(dst, manifestName), append(m, '\n'), 0o600); err != nil {
		return "", err
	}
	if st.Installed {
		return "已更新到库内版本", nil
	}
	return "已安装", nil
}

// Uninstall 摘除一枚装过的技能：只删带自家清单且没被改过的目录。
func Uninstall(name, clientRoot string) (string, error) { return uninstall(name, clientRoot) }

func uninstall(name, clientRoot string) (string, error) {
	dir := filepath.Join(clientRoot, name)
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if os.IsNotExist(err) {
		return "本来未安装（无变化）", nil
	}
	if err != nil {
		return "", fmt.Errorf("读清单失败：%w", err)
	}
	var m struct {
		Hash string `json:"hash"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Hash == "" {
		return "", fmt.Errorf("%s 的归墟清单读不懂——不敢删，请人工处置", dir)
	}
	live, _, err := hashDir(dir)
	if err != nil {
		return "", err
	}
	if live != m.Hash {
		return "", fmt.Errorf("%s 被手改过——归墟不删别人的东西，请人工处置", name)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("删除失败：%w", err)
	}
	return "已卸载", nil
}

func find(name string) (Skill, error) {
	for _, s := range List() {
		if s.Name == name {
			return s, nil
		}
	}
	return Skill{}, fmt.Errorf("内置库里没有技能：%s", name)
}

// hashFS 对 embed 树做"路径排序 + 内容拼接"的 SHA-256。
func hashFS(root string, f fs.FS) (string, int, error) {
	var paths []string
	err := fs.WalkDir(f, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		b, err := fs.ReadFile(f, p)
		if err != nil {
			return "", 0, err
		}
		fmt.Fprintf(h, "%s\x00", strings.TrimPrefix(p, root+"/"))
		h.Write(b)
		fmt.Fprintf(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil)), len(paths), nil
}

// hashDir 对磁盘目录做同款哈希（清单文件自身不参与，否则自指）。
func hashDir(dir string) (string, int, error) {
	type ent struct {
		rel string
		b   []byte
	}
	var ents []ent
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if filepath.Base(p) == manifestName {
			return nil
		}
		r, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		ents = append(ents, ent{filepath.ToSlash(r), b})
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].rel < ents[j].rel })
	h := sha256.New()
	for _, e := range ents {
		fmt.Fprintf(h, "%s\x00", e.rel)
		h.Write(e.b)
		fmt.Fprintf(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil)), len(ents), nil
}

// frontField 抠 frontmatter 的顶层键值（与 mcpwizard 同款口径，两处独立
// 实现换零跨包耦合——各二十行，不值得共享一个内部包）。只认"键: 值"一行式，
// 不解析嵌套 YAML：技能档是手写的，description / requires-mcp 够用。
func frontField(md []byte, key string) string {
	text := strings.ReplaceAll(string(md), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return ""
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return ""
	}
	for _, line := range strings.Split(text[4:4+end], "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+":"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// isTrueish 宽容布尔：true/yes/1 算真，缺省与其它值算假——声明位不搞严格解析陷阱。
func isTrueish(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "1":
		return true
	}
	return false
}
