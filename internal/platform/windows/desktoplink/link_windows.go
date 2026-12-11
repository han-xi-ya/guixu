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
	"unsafe"

	"golang.org/x/sys/windows"
)

// kernel32 供短名换算（syscall 只许落平台层，判据口径）。
var kernel32 = windows.NewLazySystemDLL("kernel32.dll")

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

// writeLink 落一个指到 target 的 .lnk 到 link。
//
// 两层防线：
//  1. 路径内嵌 -EncodedCommand（UTF-16LE base64），脚本传递不经代码页；
//  2. **COM 只碰 ASCII 临时名**：WScript 的 Save() 自己用 ANSI API 解析目标
//     路径，中文/非 ASCII 文件名在 CP437 一类的机器上直接 FileNotFoundException
//     （runner 实测，EncodedCommand 也救不了这一层）。写进同目录的 ASCII 临时
//     文件，再用 MoveFileEx(REPLACE_EXISTING) 落到真名——W 系 API，UTF-16 干净。
//     与 createIn 的"暂存→改名"同一手法，Repoint/Ensure 的换指语义（允许覆盖）
//     由 REPLACE_EXISTING 承担。
func writeLink(link, target string) error {
	target = filepath.Clean(target)
	tmp, err := os.MkdirTemp(filepath.Dir(link), ".guixu-link-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "link.lnk")
	// 临时目录名虽是 ASCII，父路径（桌面/用户目录）可能含非 ASCII——
	// 过一遍 8.3 短名，COM 只见 ASCII；拿不到短名就用原样（多数机器 8.3 关闭
	// 且路径本就干净）。
	if short := shortPath(staged); short != "" {
		staged = short
	}
	if err := writeLinkStaged(staged, target); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING); err != nil {
		return fmt.Errorf("无法落位 %s：%w", link, err)
	}
	return nil
}

// shortPath 取 8.3 短名（全 ASCII）；失败或没变短就返回空串（调用方用原样）。
func shortPath(p string) string {
	wid, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	n, _, _ := kernel32.NewProc("GetShortPathNameW").Call(uintptr(unsafe.Pointer(wid)), 0, 0)
	if n == 0 || n > 32767 {
		return ""
	}
	buf := make([]uint16, n)
	kernel32.NewProc("GetShortPathNameW").Call(uintptr(unsafe.Pointer(wid)), uintptr(unsafe.Pointer(&buf[0])), n)
	if buf[0] == 0 {
		return ""
	}
	long := windows.UTF16ToString(buf)
	if long == p || strings.ContainsAny(long, "～~") {
		return ""
	}
	return long
}

// writeLinkStaged 只在 ASCII 路径上让 WScript 动手（见 writeLink 的第二层防线）。
func writeLinkStaged(link, target string) error {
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
