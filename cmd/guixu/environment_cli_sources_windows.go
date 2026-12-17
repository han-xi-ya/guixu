package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"guixu/internal/environment/detect"
)

type cliOrigin struct {
	kind, path string
	version    string
	current    bool
	managed    bool
}

const (
	cliNpm     = "npm 安装"
	cliBinary  = "独立二进制"
	cliUnknown = "安装方式未确认"
)

func cliSamePath(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func cliNPMPackage(id string) string {
	switch id {
	case "claude":
		return "@anthropic-ai/claude-code"
	case "codex":
		return "@openai/codex"
	case detect.ToolOmp:
		return "@oh-my-pi/pi-coding-agent"
	}
	return ""
}

// cliOrigins checks the current command, conventional install locations and PATH.
// It never runs installers or infers provenance from an .exe extension alone.
func cliOrigins(id, current, managed string, saved ...string) []cliOrigin {
	npmPackage := cliNPMPackage(id)
	var nativeDir string
	local := os.Getenv("LOCALAPPDATA")
	switch id {
	case "claude":
		if home, err := os.UserHomeDir(); err == nil {
			nativeDir = filepath.Join(home, ".local", "bin")
		}
	case "codex":
		if local != "" {
			nativeDir = filepath.Join(local, "Programs", "OpenAI", "Codex", "bin")
		}
	case detect.ToolOmp:
		nativeDir = os.Getenv("PI_INSTALL_DIR")
		if nativeDir == "" && local != "" {
			nativeDir = filepath.Join(local, detect.ToolOmp)
		}
	default:
		return nil
	}
	var rows []cliOrigin
	seen := make(map[string]bool)
	add := func(path string, savedMatch bool) {
		if !filepath.IsAbs(path) || seen[strings.ToLower(filepath.Clean(path))] {
			return
		}
		active, own := cliSamePath(path, current), cliSamePath(path, managed)
		if !active && !own {
			st, err := os.Stat(path)
			if err != nil || !st.Mode().IsRegular() {
				return
			}
		}
		dir := filepath.Dir(path)
		kind := cliUnknown
		var version string
		switch {
		case own || (cliSamePath(dir, nativeDir) && strings.EqualFold(filepath.Base(path), id+".exe")):
			kind = cliBinary
		case strings.EqualFold(filepath.Base(path), id+".cmd") && npmShimPointsTo(path, npmPackage):
			version = cliNPMVersion(dir, npmPackage)
			if version != "" {
				kind = cliNpm
			}
		}
		if !active && !own && !savedMatch && kind == cliUnknown {
			return
		}
		seen[strings.ToLower(filepath.Clean(path))] = true
		rows = append(rows, cliOrigin{kind: kind, path: path, version: version, current: active, managed: own})
	}
	for _, path := range saved {
		add(path, true)
	}
	add(current, false)
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		add(filepath.Join(roaming, "npm", id+".cmd"), false)
	}
	if prefix := os.Getenv("NPM_CONFIG_PREFIX"); filepath.IsAbs(prefix) {
		add(filepath.Join(prefix, id+".cmd"), false)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			add(filepath.Join(dir, id+".cmd"), false)
		}
	}
	if filepath.IsAbs(nativeDir) {
		add(filepath.Join(nativeDir, id+".exe"), false)
	}
	add(managed, false)
	return rows
}

func cliNpmShim(shim, pkg string) bool {
	return cliNPMVersion(filepath.Dir(shim), pkg) != "" && npmShimPointsTo(shim, pkg)
}

func npmShimPointsTo(shim, pkg string) bool {
	f, err := os.Open(shim)
	if err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<10))
	f.Close()
	return err == nil && strings.Contains(strings.ToLower(strings.ReplaceAll(string(data), `\`, "/")), "node_modules/"+pkg+"/")
}

func cliNPMVersion(prefix, pkg string) string {
	manifest, err := os.Open(filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg), "package.json"))
	if err != nil {
		return ""
	}
	defer manifest.Close()
	var info struct{ Name, Version string }
	if json.NewDecoder(io.LimitReader(manifest, 1<<20)).Decode(&info) != nil || info.Name != pkg || !npmVersion.MatchString(info.Version) {
		return ""
	}
	return info.Version
}
