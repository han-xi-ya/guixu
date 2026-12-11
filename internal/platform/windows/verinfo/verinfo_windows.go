//go:build windows

// Package verinfo 是**文件版本资源读取**：归墟平台层的一个零件。
//
// 不启动可执行文件，直接读 PE 的版本信息块；调用方只见 string/[]string。
package verinfo

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Cancelled 判断错误是不是"用户主动取消"（对话框取消 / MSI 用户退出）。
func Cancelled(err error) bool {
	return errors.Is(err, windows.ERROR_CANCELLED) || errors.Is(err, windows.ERROR_INSTALL_USEREXIT)
}

// ProductVersions 返回本地化 StringFileInfo 里的全部 ProductVersion 值。
//
// 读不到（无资源、无 translation 块）时返回空切片，不报错。
func ProductVersions(path string) []string {
	var out []string
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return nil
	}
	data := make([]byte, size)
	defer runtime.KeepAlive(data)
	block := unsafe.Pointer(&data[0])
	if windows.GetFileVersionInfo(path, 0, size, block) != nil {
		return nil
	}
	var translation *uint16
	var n uint32
	if windows.VerQueryValue(block, `\VarFileInfo\Translation`, unsafe.Pointer(&translation), &n) != nil || n < 4 || n%4 != 0 {
		return nil
	}
	pairs := unsafe.Slice(translation, n/2)
	for i := 0; i < len(pairs); i += 2 {
		key := fmt.Sprintf(`\StringFileInfo\%04x%04x\ProductVersion`, pairs[i], pairs[i+1])
		var value *uint16
		if windows.VerQueryValue(block, key, unsafe.Pointer(&value), &n) == nil && n > 0 {
			out = append(out, windows.UTF16ToString(unsafe.Slice(value, n)))
		}
	}
	return out
}

// FixedVersion 返回固定版本块的 FileVersion（"a.b.c.d"）；读不到返回空串。
func FixedVersion(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 || size > 1<<20 {
		return ""
	}
	data := make([]byte, size)
	block := unsafe.Pointer(&data[0])
	if windows.GetFileVersionInfo(path, 0, size, block) != nil {
		return ""
	}
	var fixed *windows.VS_FIXEDFILEINFO
	var n uint32
	if windows.VerQueryValue(block, `\`, unsafe.Pointer(&fixed), &n) != nil || fixed == nil || uintptr(n) < unsafe.Sizeof(*fixed) || fixed.Signature != 0xfeef04bd {
		return ""
	}
	ms, ls := fixed.FileVersionMS, fixed.FileVersionLS
	if ms == 0 && ls == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&0xffff, ls>>16, ls&0xffff)
}
