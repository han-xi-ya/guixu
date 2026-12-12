// Package mcpwizard 是"设置 → AI 接入"的一键挂接引擎（口径对齐 hanxi）：
// 把 `guixu mcp` 写进已知 AI 客户端自己的配置文件，机主不用手贴片段。
//
// 纪律：
//  1. 只认建档客户端的配置路径（env 覆盖 → home 推导），目录不存在 =
//     未检测到，**拒绝凭空创建整棵目录**（fail-closed）。
//  2. 写前必备份 <文件>.guixu-bak；JSON 走"顶层键原样保留"的外科合并，
//     读不懂（含注释/坏档）就拒写并回手动片段兜底，绝不重排别人的配置。
//  3. 幂等：条目已在且等价 → "已接入（无变化）"；等价判据只看 command/args。
package mcpwizard

import (
	"os"
	"path/filepath"

	"guixu/internal/environment/detect"
)

const (
	// ServerName 是写进客户端 mcpServers 的键名。
	ServerName = "guixu"
	backupExt  = ".guixu-bak"
)

// 客户端配置文件格式。
const (
	fmtJSON = "json"
	fmtTOML = "toml"
)

type clientSpec struct {
	ID         string
	Name       string
	Format     string
	dirEnv     string // 配置目录环境变量（空 = 无覆盖通道）
	defaultDir func(home string) string
	fileName   string
}

// clientSpecs 建档表：路径解析规则与 hanxi 同源实测（omp 走
// PI_CODING_AGENT_DIR；PI_CONFIG_DIR 实测按相对拼接，刻意不建模）。
var clientSpecs = []clientSpec{
	{ID: "claude", Name: "Claude Code", Format: fmtJSON, dirEnv: "CLAUDE_CONFIG_DIR",
		defaultDir: func(home string) string { return home },
		fileName:   ".claude.json"},
	{ID: "codex", Name: "Codex", Format: fmtTOML, dirEnv: "CODEX_HOME",
		defaultDir: func(home string) string { return filepath.Join(home, ".codex") },
		fileName:   "config.toml"},
	{ID: "cursor", Name: "Cursor", Format: fmtJSON, dirEnv: "",
		defaultDir: func(home string) string { return filepath.Join(home, ".cursor") },
		fileName:   "mcp.json"},
	{ID: detect.ToolOmp, Name: detect.ToolOmp, Format: fmtJSON, dirEnv: "PI_CODING_AGENT_DIR",
		defaultDir: func(home string) string { return filepath.Join(home, ".omp", "agent") },
		fileName:   "mcp.json"},
}

// Status 是一档客户端的现场档案（面板逐行呈现）。
type Status struct {
	ID       string
	Name     string
	Path     string // 配置文件绝对路径（未检测到时为推导路径，仅展示）
	Found    bool   // 配置目录在 = 客户端有踪迹
	Attached bool   // 文件里已有等价的 guixu 条目
}

func resolve(c clientSpec, home string, env func(string) string) (dir, path string) {
	if home == "" {
		return "", ""
	}
	dir = ""
	if c.dirEnv != "" && env != nil {
		dir = env(c.dirEnv)
	}
	if dir == "" {
		dir = c.defaultDir(home)
	}
	return dir, filepath.Join(dir, c.fileName)
}

// Detect 扫全部建档客户端：目录存在性 + 现有条目状态。
func Detect(exe string) []Status {
	home, _ := os.UserHomeDir()
	out := make([]Status, 0, len(clientSpecs))
	for _, c := range clientSpecs {
		dir, path := resolve(c, home, os.Getenv)
		st := Status{ID: c.ID, Name: c.Name, Path: path}
		fi, err := os.Stat(dir)
		st.Found = err == nil && fi.IsDir()
		if st.Found {
			if data, err := os.ReadFile(path); err == nil {
				st.Attached = attachedIn(c.Format, data, exe)
			}
		}
		out = append(out, st)
	}
	return out
}

// Detach 把 guixu 从指定客户端配置里摘干净（别人的条目原样不动），
// 同样先备份；没接入过就说"本来未接入"，不装模作样改文件。
func Detach(id, exe string) (string, error) {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != id {
			continue
		}
		dir, path := resolve(c, home, os.Getenv)
		if dir == "" {
			return "", errNoHome()
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return "", errNotDetected(c.Name)
		}
		switch c.Format {
		case fmtJSON:
			return detachJSON(path, exe)
		case fmtTOML:
			return detachTOML(path, exe)
		}
	}
	return "", errUnknownClient(id)
}

// Attach 把 guixu 写进指定客户端配置，返回上屏话术。
func Attach(id, exe string) (string, error) {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != id {
			continue
		}
		dir, path := resolve(c, home, os.Getenv)
		if dir == "" {
			return "", errNoHome()
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return "", errNotDetected(c.Name)
		}
		switch c.Format {
		case fmtJSON:
			return attachJSON(path, exe)
		case fmtTOML:
			return attachTOML(path, exe)
		}
	}
	return "", errUnknownClient(id)
}
