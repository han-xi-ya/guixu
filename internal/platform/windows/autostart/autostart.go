//go:build windows

// Package autostart 管理**开机自启**（HKCU 的 Run 键）。
//
// 命名（定死，**不许改**）：
//
//	值名：guixu
//	位置：HKCU\Software\Microsoft\Windows\CurrentVersion\Run
//
// **值名不得与 旧实现/ 旧实现相同** —— 三家都往同一个 Run 键写值，
// 值名撞车会互相顶掉（谁后开机谁覆盖谁），用户的开机项就只剩一家，
// 而且**没有人会发现**（自启少了一项，不报错、不留痕）。
//
// 口径：本包只管**一个值名**。
// 写只写自己那个值，删只删自己那个值 —— Run 键里别人的值
// （微信、Steam、Office……）一律不碰。这条不是客气，是**必须的**：
// 删错一个值就是悄悄改了用户机器的启动行为。
//
// 为什么用 HKCU 而不是 HKLM：HKLM 要管理员权限，写不进去就得提权；
// 而"这台电脑上用归墟的用户要自启"本来就是 per-user 的事。
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	// ValueName 是归墟的开机自启注册表值名。
	//
	// **不许与 旧实现/ 旧实现重名** —— 同键同名会互相顶掉。
	ValueName = "guixu"

	// runKeyPath 是当前用户的 Run 键（相对 HKCU）。
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
)

// Set 开启开机自启：把当前可执行文件路径写进 Run 键。
func Set() error {
	return SetArgs()
}

// SetArgs 开启开机自启，并带上启动参数。
//
// 写进去的命令行是**带引号的绝对路径**（`"C:\path\guixu.exe" --minimized`）——
// 路径里有空格时不加引号，开机会静默失败，而静默失败没人查。
func SetArgs(args ...string) error {
	return setArgs(runKeyPath, args...)
}

func setArgs(path string, args ...string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("取当前可执行文件路径失败：%w", err)
	}
	if exePath, err = filepath.Abs(exePath); err != nil {
		return fmt.Errorf("取可执行文件绝对路径失败：%w", err)
	}

	// 可执行文件路径**永远**加引号（哪怕当前路径没有空格）：
	// 归墟会被搬到带空格的目录（"C:\Program Files\guixu"），
	// 到时候再改引号逻辑就是"开机静默失败"这种查不出来的坑。
	cmd := `"` + strings.ReplaceAll(exePath, `"`, `\"`) + `"`
	for _, a := range args {
		cmd += " " + quote(a)
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开 Run 键失败（%s）：%w", path, err)
	}
	defer k.Close()

	if err := k.SetStringValue(ValueName, cmd); err != nil {
		return fmt.Errorf("写 Run\\%s 失败：%w", ValueName, err)
	}
	return nil
}

// Disable 关闭开机自启：**只删自己那一个值名**。
//
// Run 键里其它值一律不动；自己那值本来就不在，也不算错（幂等）。
func Disable() error {
	return disable(runKeyPath)
}

func disable(path string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			// 连 Run 键都没有 = 本来就没有自启可关
			return nil
		}
		return fmt.Errorf("打开 Run 键失败（%s）：%w", path, err)
	}
	defer k.Close()

	if err := k.DeleteValue(ValueName); err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("删 Run\\%s 失败：%w", ValueName, err)
	}
	return nil
}

// Read 回读当前用户的归墟启动项。仅缺项是关闭；读错或指向别处时保留原文和原因。
func Read() (cmd string, enabled bool, err error) {
	return read(runKeyPath)
}

func read(path string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return readError(err)
	}
	defer k.Close()
	cmd, _, err := k.GetStringValue(ValueName)
	if err != nil {
		return readError(err)
	}
	exe, err := os.Executable()
	if err != nil {
		return cmd, false, err
	}
	got := parseExe(cmd)
	if !filepath.IsAbs(got) || !strings.EqualFold(filepath.Clean(got), filepath.Clean(exe)) {
		return cmd, false, fmt.Errorf("自启项未指向当前程序 %s", exe)
	}
	return cmd, true, nil
}

func readError(err error) (string, bool, error) {
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return "", false, fmt.Errorf("读取自启项 %s 失败：%w", ValueName, err)
}

// parseExe 从 Run 值里取出可执行文件路径：
// 带引号取第一段引号内容，否则取第一个空白前的整段。
func parseExe(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if strings.HasPrefix(cmd, `"`) {
		if i := strings.Index(cmd[1:], `"`); i >= 0 {
			return cmd[1 : 1+i]
		}
		return ""
	}
	if i := strings.IndexAny(cmd, " \t"); i >= 0 {
		return cmd[:i]
	}
	return cmd
}

// quote 按 Windows 命令行规则加引号（路径含空格或引号时才加）。
func quote(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}
