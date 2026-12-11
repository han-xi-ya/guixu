package desktoplink

import (
	"encoding/base64"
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
//
// **路径一律内嵌进 -EncodedCommand（UTF-16LE base64）**，不走环境变量：
// 环境变量/脚本正文经过 PowerShell 5.1 的 ANSI 代码页中转，中文快捷方式名
// 会被折成 `?`（runner CP437 实测：Save 抛 FileNotFoundException、
// CreateShortcut 静默返回空 shortcut；本机 GBK 恰好能往返所以从没露馅）。
// -EncodedCommand 是 UTF-16 直通，彻底绕开代码页。
func writeLink(link, target string) error {
	target = filepath.Clean(target)
	const script = "$ErrorActionPreference='Stop';$s=(New-Object -ComObject WScript.Shell).CreateShortcut(LINKPH);$s.TargetPath=TARGETPH;$s.WorkingDirectory=[IO.Path]::GetDirectoryName(TARGETPH);$s.Save()"
	body := strings.ReplaceAll(script, "LINKPH", psQuote(link))
	body = strings.ReplaceAll(body, "TARGETPH", psQuote(target))
	encoded := base64.StdEncoding.EncodeToString(utf16le(body))
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("写快捷方式失败：%w：%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// psQuote 把字符串包成 PowerShell 单引号字面量（内部单引号翻倍转义）。
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// utf16le 把 Go 字符串编成 Windows 宽字符字节（-EncodedCommand 要求 UTF-16LE）。
func utf16le(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, r := range s {
		if r > 0xFFFF {
			r -= 0x10000
			lo := uint16(0xD800 + (r >> 10))
			hi := uint16(0xDC00 + (r & 0x3FF))
			out = append(out, byte(lo), byte(lo>>8), byte(hi), byte(hi>>8))
			continue
		}
		u := uint16(r)
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}
