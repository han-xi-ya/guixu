package standalone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"guixu/internal/platform/windows/filelock"
	"guixu/internal/platform/windows/procexec"
)

func toolEnv(tool Tool) []string {
	if tool.ID == "claude" {
		env := os.Environ()
		for i, entry := range env {
			key, _, _ := strings.Cut(entry, "=")
			if strings.EqualFold(key, "DISABLE_UPDATES") {
				env[i] = "DISABLE_UPDATES=1"
				return env
			}
		}
		return append(env, "DISABLE_UPDATES=1")
	}
	return os.Environ()
}

func checkBinary(ctx context.Context, tool Tool, dir, want string) error {
	exe := filepath.Join(dir, tool.Exe)
	if tool.ID == "claude" {
		if err := procexec.VerifyAnthropicCLI(ctx, exe); err != nil {
			return err
		}
	}
	if tool.ID == "codex" {
		meta, err := os.ReadFile(filepath.Join(dir, "codex-package.json"))
		if err != nil {
			return err
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(meta, &values); err != nil {
			return fmt.Errorf("Codex 独立包描述无效：%w", err)
		}
		if _, ok := values["execServer"]; ok {
			if st, err := os.Stat(filepath.Join(dir, "bin", "codex-exec-server.exe")); err != nil || !st.Mode().IsRegular() {
				return errors.New("Codex 独立包缺少执行服务程序")
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := procexec.ProbeCLI(ctx, exe, dir, toolEnv(tool))
	if err != nil {
		return fmt.Errorf("独立版无法运行版本检查：%w", err)
	}
	v := strings.TrimSpace(string(out))
	switch tool.ID {
	case "claude":
		v, _ = strings.CutSuffix(v, " (Claude Code)")
	case "codex":
		v, _ = strings.CutPrefix(v, "codex-cli ")
	case "omp":
		v, _ = strings.CutPrefix(v, "omp/")
		v, _ = strings.CutPrefix(v, "v")
	}
	if v != want {
		return fmt.Errorf("独立版未报告预期版本 %s", want)
	}
	return nil
}

// Launch uses Guixu's copy explicitly; an external command on PATH never intercepts it.
func (m *Manager) Launch(id string) error {
	tool, _ := Lookup(id)
	dir, err := m.dir(id)
	if err != nil {
		return err
	}
	lock, err := filelock.Acquire(filepath.Join(filepath.Dir(dir), id+".lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	current, err := m.Inspect(id)
	if err != nil {
		return err
	}
	if current.Path == "" {
		return errors.New("没有归墟管理的独立二进制")
	}
	cwd, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return procexec.LaunchCLI(current.Path, cwd, toolEnv(tool))
}
