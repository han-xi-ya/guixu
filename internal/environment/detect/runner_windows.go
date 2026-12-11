package detect

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"guixu/internal/platform/windows/sysdir"
)

func runVersionCommand(ctx context.Context, exe string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !filepath.IsAbs(exe) {
		return "", fmt.Errorf("不是绝对路径")
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	switch strings.ToLower(filepath.Ext(exe)) {
	case ".exe", ".com":
	case ".cmd", ".bat":
		dir, err := sysdir.System()
		if err != nil {
			return "", err
		}
		cmd.Path = filepath.Join(dir, "cmd.exe")
		// Only built-in flags enter cmd syntax; expand the quoted path once as data.
		cmd.SysProcAttr.CmdLine = `cmd.exe /d /v:off /s /c ""%GUIXU_VERSION_PROBE%" ` + strings.Join(args, " ") + `"`
	default:
		return "", fmt.Errorf("不支持的可执行文件类型")
	}
	cmd.Dir = filepath.Dir(os.Getenv("SystemRoot"))
	cmd.Env = append(os.Environ(), "GUIXU_VERSION_PROBE="+exe, "GOTOOLCHAIN=local", "COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_AUTO_PIN=0", "COREPACK_ENABLE_PROJECT_SPEC=0", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "NPM_CONFIG_OFFLINE=true", "NPM_CONFIG_UPDATE_NOTIFIER=false")
	cmd.WaitDelay = 300 * time.Millisecond
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return string(out), err
}
