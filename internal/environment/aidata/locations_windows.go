package aidata

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"guixu/internal/environment/detect"
)

type location struct {
	name, label string
	isDir       bool
	cleanup     bool // Only known caches and diagnostic logs, never an entire data root.
}

var claudeLocations = []location{
	{name: "projects", label: "项目会话与记忆", isDir: true},
	{name: "sessions", label: "会话状态", isDir: true},
	{name: "file-history", label: "文件历史", isDir: true},
	{name: "plugins", label: "插件", isDir: true},
	{name: "skills", label: "技能", isDir: true},
	{name: "debug", label: "调试日志", isDir: true, cleanup: true},
	{name: "backups", label: "配置备份", isDir: true},
	{name: "settings.json", label: "用户设置"},
	{name: "CLAUDE.md", label: "用户指令"},
}

var codexLocations = []location{
	{name: "sessions", label: "会话", isDir: true},
	{name: "archived_sessions", label: "已归档会话", isDir: true},
	{name: "log", label: "日志", isDir: true, cleanup: true},
	{name: "cache", label: "缓存", isDir: true, cleanup: true},
	{name: "skills", label: "技能", isDir: true},
	{name: "rules", label: "规则", isDir: true},
	{name: "config.toml", label: "用户配置"},
	{name: "AGENTS.md", label: "用户指令"},
	{name: "history.jsonl", label: "命令历史"},
}

var ompRootLocations = []location{
	{name: "run", label: "运行状态", isDir: true},
	{name: "ghidra", label: "Ghidra 与运行环境", isDir: true},
	{name: "cache", label: "根目录缓存", isDir: true, cleanup: true},
	{name: "natives", label: "本机组件", isDir: true},
	{name: "browser-relay", label: "浏览器中继", isDir: true},
	{name: "logs", label: "日志", isDir: true, cleanup: true},
	{name: "plugins", label: "插件", isDir: true},
}

var ompAgentLocations = []location{
	{name: "sessions", label: "代理会话", isDir: true},
	{name: "blobs", label: "代理会话附件", isDir: true},
	{name: "memories", label: "代理记忆", isDir: true},
	{name: "cache", label: "代理缓存", isDir: true, cleanup: true},
	{name: "skills", label: "代理技能", isDir: true},
	{name: "config.yml", label: "代理配置"},
	{name: "config.yaml", label: "代理配置（兼容）"},
	{name: "mcp.json", label: "代理 MCP 配置"},
	{name: ".mcp.json", label: "代理 MCP 配置（兼容）"},
	{name: "AGENTS.md", label: "代理指令"},
}

func (s *inventory) discover(id, home string) {
	switch id {
	case "claude":
		s.discoverStandard(home, "CLAUDE_CONFIG_DIR", ".claude", claudeLocations)
		if root := s.resolveRoot(absoluteOverride("CLAUDE_CONFIG_DIR")); root != "" {
			s.add(root, location{name: ".claude.json", label: "自定义目录全局配置"})
		}
		if root := s.resolveRoot(home); root != "" {
			s.add(root, location{name: ".claude.json", label: "用户主目录全局配置"})
		}
	case "codex":
		s.discoverStandard(home, "CODEX_HOME", ".codex", codexLocations)
	case detect.ToolOmp:
		s.discoverOMP(home)
	}
}

func (s *inventory) discoverStandard(home, key, name string, groups []location) {
	override := absoluteOverride(key)
	standard := filepath.Join(home, name)
	if override != "" && !samePath(override, standard) {
		s.addGroup(s.resolveRoot(override), "当前数据目录（"+key+"）", groups)
		s.addGroup(s.resolveRoot(standard), "默认数据目录（其他位置）", groups)
		return
	}
	s.addGroup(s.resolveRoot(standard), "当前数据目录", groups)
}

func (s *inventory) discoverOMP(home string) {
	standard := filepath.Join(home, ".omp")
	base := standard
	// Upstream getBaseConfigRoot joins this name underneath homedir, rather
	// than using it as an absolute override. Do not inventory outside home.
	if name := os.Getenv("PI_CONFIG_DIR"); filepath.IsLocal(name) {
		base = filepath.Join(home, name)
	}
	baseRoot := s.resolveRoot(base)
	s.addGroup(baseRoot, "全局数据目录", ompRootLocations)

	profile := profileFromEnv()
	agentOverride := absoluteOverride("PI_CODING_AGENT_DIR")
	if profile != "" {
		if baseRoot != "" {
			profileRoot := s.add(baseRoot, location{name: filepath.Join("profiles", profile), label: "当前命名配置档目录", isDir: true})
			s.addGroup(profileRoot, "当前命名配置档目录", ompRootLocations)
			s.addAgent(profileRoot, "当前代理目录（命名配置档）")
		}
		s.addGroup(s.resolveRoot(agentOverride), "自定义默认代理目录（非当前配置档）", ompAgentLocations)
		s.addAgent(baseRoot, "默认代理目录（非当前配置档）")
	} else if agentOverride != "" && !samePath(agentOverride, filepath.Join(base, "agent")) {
		s.addGroup(s.resolveRoot(agentOverride), "当前代理目录（PI_CODING_AGENT_DIR）", ompAgentLocations)
		s.addAgent(baseRoot, "默认代理目录（其他位置）")
	} else {
		s.addAgent(baseRoot, "当前代理目录")
	}
	if !samePath(base, standard) {
		standardRoot := s.resolveRoot(standard)
		s.addGroup(standardRoot, "默认全局数据目录（其他位置）", ompRootLocations)
		s.addAgent(standardRoot, "默认代理目录（其他位置）")
	}
}

func (s *inventory) addAgent(root, label string) {
	if root != "" {
		s.addGroup(s.add(root, location{name: "agent", label: label, isDir: true}), label, ompAgentLocations)
	}
}

func absoluteOverride(key string) string {
	value := os.Getenv(key)
	if value == "" {
		return ""
	}
	// Relative explicit paths such as PI_CODING_AGENT_DIR are resolved by the
	// CLI against its process cwd, unlike PI_CONFIG_DIR, which is a home child.
	path, err := filepath.Abs(value)
	if err != nil {
		return ""
	}
	return path
}

var (
	profileName     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	reservedProfile = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)
)

func profileFromEnv() string {
	profile, set := os.LookupEnv("OMP_PROFILE")
	if !set {
		profile = os.Getenv("PI_PROFILE")
	}
	profile = strings.TrimSpace(profile)
	if profile == "default" || strings.HasSuffix(profile, ".") || !profileName.MatchString(profile) || reservedProfile.MatchString(profile) {
		return ""
	}
	return profile
}
