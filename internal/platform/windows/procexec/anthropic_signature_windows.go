package procexec

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"guixu/internal/platform/windows/sysdir"
)

// VerifyAnthropicCLI uses Windows' Authenticode policy, then checks the exact simple
// subject name of the certificate that passed that policy. The staged program
// is data, not a command: its path never becomes part of the PowerShell script.
func VerifyAnthropicCLI(ctx context.Context, path string) error {
	system, err := sysdir.System()
	if err != nil {
		return fmt.Errorf("定位 Windows PowerShell：%w", err)
	}
	const script = `$ErrorActionPreference = 'Stop'
$env:PSModulePath = [IO.Path]::Combine($PSHOME, 'Modules')
$sig = Microsoft.PowerShell.Security\Get-AuthenticodeSignature -LiteralPath $env:GUIXU_CLAUDE_SIGNATURE_PATH
if ($sig.Status -ne [System.Management.Automation.SignatureStatus]::Valid -or $null -eq $sig.SignerCertificate) { exit 2 }
$publisher = $sig.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName, $false)
if (-not [string]::Equals($publisher, 'Anthropic, PBC', [StringComparison]::Ordinal)) { exit 3 }
exit 0`

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = system
	cmd.Env = append(cmd.Environ(), "GUIXU_CLAUDE_SIGNATURE_PATH="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("验证 Claude Code 的 Authenticode：%w", ctx.Err())
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			switch exit.ExitCode() {
			case 2:
				return errors.New("Claude Code 没有有效的 Authenticode 签名")
			case 3:
				return errors.New("Claude Code 的 Authenticode 发布者不是 Anthropic, PBC")
			}
		}
		return fmt.Errorf("验证 Claude Code 的 Authenticode：%w", err)
	}
	return nil
}
