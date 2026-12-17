package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"guixu/internal/platform/windows/sysdir"
)

const gitBashProfile = "git-bash"

type terminalCommand struct {
	exe       string
	args, env []string
}

func savedTerminalEnvironment() ([]string, error) {
	return windows.GetCurrentProcessToken().Environ(false)
}

func terminalEnv(env []string, key string) string {
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

func terminalLookPath(env []string, name string) string {
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, `\/:*?"<>|`) {
		return ""
	}
	exts := []string{""}
	if filepath.Ext(name) == "" {
		raw := terminalEnv(env, "PATHEXT")
		if raw == "" {
			raw = ".COM;.EXE;.BAT;.CMD"
		}
		exts = strings.Split(raw, ";")
	}
	for _, dir := range filepath.SplitList(terminalEnv(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, ext := range exts {
			if ext != "" && (!strings.HasPrefix(ext, ".") || strings.ContainsAny(ext, `\/:*?"<>|`)) {
				continue
			}
			path := filepath.Join(dir, name+ext)
			if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func gitBashFromRoot(root string) string {
	if !filepath.IsAbs(root) {
		return ""
	}
	// A Git-for-Windows installation includes the Git Bash launcher; don't
	// mistake an unrelated git.exe and Bash in a shared bin directory for it.
	if st, err := os.Stat(filepath.Join(root, "git-bash.exe")); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	bash := filepath.Join(root, "bin", "bash.exe")
	if st, err := os.Stat(bash); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	for _, sub := range []string{"cmd", "bin"} {
		if st, err := os.Stat(filepath.Join(root, sub, "git.exe")); err == nil && st.Mode().IsRegular() {
			return bash
		}
	}
	return ""
}

func terminalGitBash(env []string) string {
	if path := terminalLookPath(env, "git.exe"); path != "" {
		dir := filepath.Dir(path)
		for range 3 {
			if bash := gitBashFromRoot(dir); bash != "" {
				return bash
			}
			dir = filepath.Dir(dir)
		}
	}
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			k, err := registry.OpenKey(hive, `SOFTWARE\GitForWindows`, registry.QUERY_VALUE|view)
			if err != nil {
				continue
			}
			root, _, err := k.GetStringValue("InstallPath")
			k.Close()
			if err == nil {
				if bash := gitBashFromRoot(root); bash != "" {
					return bash
				}
			}
		}
	}
	return ""
}

func terminalAIPath(env []string, id string) string {
	path := terminalLookPath(env, id)
	if path == "" {
		return ""
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com", ".cmd", ".bat":
		return path
	}
	return ""
}

func terminalCommandFor(env []string, profile string) (terminalCommand, error) {
	switch profile {
	case "cmd.exe", "powershell.exe":
		system, err := sysdir.System()
		if err != nil {
			return terminalCommand{}, err
		}
		if profile == "cmd.exe" {
			return terminalCommand{filepath.Join(system, profile), []string{"/d"}, env}, nil
		}
		return terminalCommand{filepath.Join(system, "WindowsPowerShell", "v1.0", profile), []string{"-NoLogo", "-NoProfile"}, env}, nil
	case gitBashProfile:
		exe := terminalGitBash(env)
		if exe == "" {
			return terminalCommand{}, fmt.Errorf("未找到 Git Bash")
		}
		return terminalCommand{exe, []string{"--login", "-i"}, append(env, "CHERE_INVOKING=1", "MSYSTEM=MINGW64", "TERM=xterm-256color")}, nil
	default:
		exe := terminalAIPath(env, profile)
		if exe == "" {
			return terminalCommand{}, fmt.Errorf("Windows 保存的 PATH 中未找到可打开的 %s", profile)
		}
		if ext := strings.ToLower(filepath.Ext(exe)); ext == ".cmd" || ext == ".bat" {
			system, err := sysdir.System()
			if err != nil {
				return terminalCommand{}, err
			}
			// The only cmd program text is fixed. The quoted entry is a single-pass
			// environment expansion with delayed expansion disabled, never text from the UI.
			return terminalCommand{filepath.Join(system, "cmd.exe"), []string{"/d", "/v:off", "/c", "%GUIXU_TERMINAL_ENTRY%"}, append(env, `GUIXU_TERMINAL_ENTRY="`+exe+`"`)}, nil
		}
		return terminalCommand{exe, nil, env}, nil
	}
}
