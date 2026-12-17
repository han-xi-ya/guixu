package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

func preferredHostedPattern(s spec.Spec) string {
	if s.Asset.DotNetDesktopPattern == "" || runtime.GOARCH != "amd64" {
		return ""
	}
	root := os.Getenv("DOTNET_ROOT_X64")
	if root == "" {
		root = os.Getenv("DOTNET_ROOT")
	}
	if root == "" {
		root = filepath.Join(os.Getenv("ProgramFiles"), "dotnet")
	}
	if filepath.IsAbs(root) && hasDesktopRuntime(root, s.Asset.DotNetDesktopMajor) {
		return s.Asset.DotNetDesktopPattern
	}
	return ""
}

func hasDesktopRuntime(root string, major int) bool {
	for _, framework := range [...]string{"Microsoft.WindowsDesktop.App", "Microsoft.NETCore.App"} {
		dir := filepath.Join(root, "shared", framework)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		found := false
		for _, entry := range entries {
			v, err := ParseVersion(entry.Name())
			if !entry.IsDir() || err != nil || len(v.Core) != 3 || v.Core[0] != major || v.Prerelease != "" || v.Build != "" {
				continue
			}
			if st, err := os.Stat(filepath.Join(dir, entry.Name(), framework+".deps.json")); err == nil && st.Mode().IsRegular() {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// An explicit choice has no fallback: asking for a package can never install the other one.
func variantSpec(s spec.Spec, variant spec.PackageVariant, preferred string) (spec.Spec, string, error) {
	if variant == "" {
		return s, preferred, nil
	}
	if s.Asset.DotNetDesktopPattern == "" {
		return s, "", errors.New("此软件不支持选择安装包")
	}
	s.Asset.LegacyPattern = ""
	switch variant {
	case spec.PackageStandalone:
	case spec.PackageSlim:
		if preferred == "" {
			return s, "", fmt.Errorf("精简版需要 x64 .NET %d 桌面运行时", s.Asset.DotNetDesktopMajor)
		}
		s.Asset.Pattern = preferred
	default:
		return s, "", fmt.Errorf("未知安装包 %q（应为 slim 或 standalone）", variant)
	}
	return s, "", nil
}

func variantReceipt(s spec.Spec, p *InstallPlan, book *ledger.OwnLedger) (ledger.TakeoverRecord, error) {
	var previous ledger.TakeoverRecord
	if !strings.EqualFold(s.Asset.Kind, "bareExe") || !s.Layout.AnchorAtRoot {
		return previous, errors.New("只有单文件便携包支持原地切换")
	}
	if e := book.Entries[p.ID]; e != nil {
		previous = e.Takeovers[p.Version]
	}
	if previous.Kind != ledger.KindFetch || previous.Tag != p.Tag || previous.ExeSHA256 == "" {
		return previous, errors.New("只有经官方校验安装的相同版本可以切换安装包")
	}
	if previous.Asset == p.Asset {
		if err := checkExisting(s, p, book); err != nil {
			return previous, err
		}
		return previous, errors.New("已登记的主程序不在盘上，无法切换安装包")
	}
	for _, pattern := range [...]string{s.Asset.Pattern, s.Asset.DotNetDesktopPattern} {
		if previous.Asset == strings.ReplaceAll(pattern, "{version}", p.Version) {
			return previous, nil
		}
	}
	return previous, errors.New("已有安装包不是可切换的变体")
}

func replaceVariant(root string, p *InstallPlan, book *ledger.OwnLedger, previous, receipt ledger.TakeoverRecord, staging string) error {
	if err := plainDirs(p.To); err != nil {
		return err
	}
	exe := filepath.Join(p.To, p.ExeRel)
	if err := layoutFile(p.To, p.ExeRel); err != nil {
		return err
	}
	got, err := artifact.HashFile(exe)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, previous.ExeSHA256) {
		return fmt.Errorf("本地主程序与安装凭据不符，未替换：%s", exe)
	}
	procs, err := procinfo.FindByName(p.ExeRel)
	if err != nil {
		return err
	}
	for _, proc := range procs {
		if proc.DetailErr != nil || !filepath.IsAbs(proc.Path) || strings.EqualFold(exe, proc.Path) {
			return fmt.Errorf("请先退出占用程序或无法核实身份的实例（PID %d）", proc.PID)
		}
	}

	// Keep the old verified image outside temporary staging until the ledger commits.
	// If rollback itself fails it remains available for manual recovery.
	backups := filepath.Join(root, "backups")
	if err := os.Mkdir(backups, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := plainDirs(backups); err != nil {
		return err
	}
	backupDir, err := os.MkdirTemp(backups, p.ID+"-"+p.Version+"-")
	if err != nil {
		return err
	}
	backup := filepath.Join(backupDir, p.ExeRel)
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.Remove(backup)
			_ = os.Remove(backupDir)
		}
	}()
	if err := os.Link(exe, backup); err != nil {
		return err
	}
	if err := procexec.MoveOver(filepath.Join(staging, p.ExeRel), exe); err != nil {
		return fmt.Errorf("替换主程序失败：%w", err)
	}
	book.RecordInstall(p.ID, p.Version, receipt)
	if err := book.Write(root); err != nil {
		if rollback := procexec.MoveOver(backup, exe); rollback != nil {
			keepBackup = true
			return errors.Join(err, fmt.Errorf("主程序未能回滚，备份保留在 %s：%w", backup, rollback))
		}
		return fmt.Errorf("写账失败，已还原主程序：%w", err)
	}
	if err := os.Remove(staging); err != nil {
		return fmt.Errorf("已切换安装包，但清理临时目录 %s 失败：%w", staging, err)
	}
	return nil
}

func installedPackageLabel(s spec.Spec, version, asset string) string {
	if asset == "" {
		return ""
	}
	switch asset {
	case strings.ReplaceAll(s.Asset.DotNetDesktopPattern, "{version}", version):
		return "精简版"
	case strings.ReplaceAll(s.Asset.Pattern, "{version}", version):
		return "独立版"
	}
	return ""
}

func hostedPackageChoices(s spec.Spec, r artifact.Release, preferred string, installed bool, receipt ledger.TakeoverRecord) []spec.PackageChoice {
	version := NormalizeVersion(r.TagName)
	if installed && (receipt.Kind != ledger.KindFetch || receipt.Tag != r.TagName || receipt.ExeSHA256 == "" || installedPackageLabel(s, version, receipt.Asset) == "") {
		return nil
	}
	var choices []spec.PackageChoice
	for _, variant := range [...]spec.PackageVariant{spec.PackageSlim, spec.PackageStandalone} {
		pattern := s.Asset.Pattern
		if variant == spec.PackageSlim {
			pattern = s.Asset.DotNetDesktopPattern
		}
		name := strings.ReplaceAll(pattern, "{version}", version)
		if name == receipt.Asset {
			continue
		}
		candidate := s
		candidate.Asset.Pattern, candidate.Asset.LegacyPattern = pattern, ""
		a, err := pickHosted(candidate, r, "")
		if err != nil {
			continue
		}
		p := spec.PackageChoice{Variant: variant, Label: installedPackageLabel(s, version, name), SizeText: HumanBytes(a.Size)}
		if _, err := officialDigest(s, a); err != nil {
			p.BlockedNote = "缺少官方 SHA-256 摘要"
		} else if variant == spec.PackageSlim && preferred == "" {
			p.BlockedNote = fmt.Sprintf("需要 x64 .NET %d 桌面运行时", s.Asset.DotNetDesktopMajor)
		}
		choices = append(choices, p)
	}
	return choices
}
