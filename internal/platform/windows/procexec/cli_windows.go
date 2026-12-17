package procexec

import (
	"context"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// ProbeCLI runs a non-interactive version check without opening a console.
func ProbeCLI(ctx context.Context, exe, dir string, env []string) ([]byte, error) {
	return HiddenCLIOutput(ctx, exe, dir, env, "--version")
}

// HiddenCLIOutput executes an absolute native executable without shell interpretation.
func HiddenCLIOutput(ctx context.Context, exe, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	return cmd.Output()
}
