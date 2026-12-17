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
	"encoding/json"
	"os"
	"path/filepath"

	"guixu/internal/environment/detect"
)

// RegisteredArgs reads the arguments of an exact JSON command without returning its environment.
func RegisteredArgs(clientID, name, exe string) []string {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != clientID || c.Format != fmtJSON {
			continue
		}
		_, path := resolve(c, home, os.Getenv)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var top map[string]json.RawMessage
		if json.Unmarshal(stripBOM(data), &top) != nil {
			return nil
		}
		raw, ok := serverOf(top, name)
		if !ok || entryCommand(raw) != filepath.ToSlash(exe) {
			return nil
		}
		var entry struct {
			Args []string `json:"args"`
		}
		if json.Unmarshal(raw, &entry) == nil {
			return entry.Args
		}
	}
	return nil
}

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
				st.Attached = attachedIn(c.Format, data, guixuServer, exe)
			}
		}
		out = append(out, st)
	}
	return out
}

// ClientInfo 是一档建档客户端的现场（供任意托管软件的接入面板逐行呈现）。
type ClientInfo struct {
	ID, Name, Path string
	Found          bool // 配置目录在 = 客户端有踪迹
}

// Clients 列全部建档客户端及其配置路径与存在性（不判某枚服务的接入状态）。
func Clients() []ClientInfo {
	home, _ := os.UserHomeDir()
	out := make([]ClientInfo, 0, len(clientSpecs))
	for _, c := range clientSpecs {
		dir, path := resolve(c, home, os.Getenv)
		fi, err := os.Stat(dir)
		out = append(out, ClientInfo{ID: c.ID, Name: c.Name, Path: path, Found: err == nil && fi.IsDir()})
	}
	return out
}

// Inspect 查某客户端配置里 sv 这枚服务（按 command 定位）的现场：
// 配置目录在不在、条目在不在、配置文件路径。fail-closed：目录不在只报 found=false。
func Inspect(clientID string, sv ServerSpec, exe string) (found, attached bool, path string, err error) {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != clientID {
			continue
		}
		dir, p := resolve(c, home, os.Getenv)
		if dir == "" {
			return false, false, p, errNoHome()
		}
		fi, serr := os.Stat(dir)
		found = serr == nil && fi.IsDir()
		path = p
		if found {
			if data, rerr := os.ReadFile(p); rerr == nil {
				attached = attachedIn(c.Format, data, sv, exe)
			}
		}
		return found, attached, path, nil
	}
	return false, false, "", errUnknownClient(clientID)
}

// Detach 把 guixu 从指定客户端配置里摘干净（别人的条目原样不动），
// 同样先备份；没接入过就说"本来未接入"，不装模作样改文件。
// 正文在 attach.go 的 DetachServer 包装。

// Attach 把 guixu 写进指定客户端配置，返回上屏话术。
// 正文在 attach.go 的 AttachServer 包装。
