package desktoplink

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// Create 在桌面写 <name>.lnk，**直指目标程序真身**（工作目录取目标所在目录），
// 同名已存在则拒绝、绝不覆盖 —— 桌面上同名条目可能是机主自己放的。
func Create(name, target string) (string, error) {
	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	return createIn(desktop, name, target)
}

// Repoint 把一个归墟自己创建的 .lnk 改指新目标（版本切换后跟链用）。
// 只接 .lnk 路径；调用方须持有"这条链是我建的"凭据（快捷方式记录），
// 因此这里允许就地替换。
func Repoint(linkPath, target string) error {
	if !strings.EqualFold(filepath.Ext(linkPath), ".lnk") {
		return fmt.Errorf("不是快捷方式文件：%s", linkPath)
	}
	if _, err := os.Lstat(linkPath); err != nil {
		return err
	}
	return writeLink(linkPath, target)
}

// Ensure 保证桌面有 <name>.lnk 指向 target：没有就建（不覆盖他人同名项），
// 已有同名且是 .lnk 就地改指 —— 给归墟自己的快捷方式用（更新后要换指）。
func Ensure(name, target string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, `/\:*?"<>|`) {
		return "", fmt.Errorf("无效快捷方式名 %q", name)
	}
	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return "", err
	}
	path := filepath.Join(desktop, name+".lnk")
	if st, err := os.Lstat(path); err == nil {
		if st.IsDir() {
			return "", fmt.Errorf("桌面同名项是目录，不动它：%s", path)
		}
		return path, writeLink(path, target)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return createIn(desktop, name, target)
}

func createIn(dir, name, target string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, `/\:*?"<>|`) {
		return "", fmt.Errorf("无效快捷方式名 %q", name)
	}
	target = filepath.Clean(target)
	if !filepath.IsAbs(target) {
		return "", errors.New("快捷方式目标必须是绝对路径")
	}
	link := filepath.Join(dir, name+".lnk")
	if _, err := os.Lstat(link); err == nil {
		return "", fmt.Errorf("同名快捷方式已存在，不覆盖：%s", link)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".guixu-link-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "launcher.lnk")
	if err := writeLink(staged, target); err != nil {
		return "", err
	}
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return "", err
	}
	to, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return "", err
	}
	// MoveFile, unlike os.Rename on Windows, never replaces an existing entry.
	if err := windows.MoveFile(from, to); err != nil {
		return "", fmt.Errorf("无法创建 %s（不覆盖已有文件）：%w", link, err)
	}
	return link, nil
}

// writeLink 用 WScript.Shell 写 TargetPath/WorkingDirectory；临时路径就地覆盖
// （Repoint/Ensure 的语义本来就是换指）。
func writeLink(link, target string) error {
	target = filepath.Clean(target)
	const script = "$ErrorActionPreference='Stop';$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:GX_LINK);$s.TargetPath=$env:GX_TARGET;$s.WorkingDirectory=[IO.Path]::GetDirectoryName($env:GX_TARGET);$s.Save()"
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "GX_LINK="+link, "GX_TARGET="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("写快捷方式失败：%w：%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
