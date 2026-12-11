//go:build windows

// Package porttable 是**扩展 TCP/UDP 端点表**：归墟平台层的一个零件。
//
// GetExtendedTcpTable/GetExtendedUdpTable 的缓冲协商（ERROR_INSUFFICIENT_BUFFER
// 重试）收在这里；调用方拿到含 4 字节计数头的原始表字节，自行按行距解析。
package porttable

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIphlpapi             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = modIphlpapi.NewProc("GetExtendedUdpTable")
)

// fetch 协商缓冲并返回原始表（含计数头）。失败时返回系统的错误码。
func fetch(proc *windows.LazyProc, class uintptr, v6 bool) ([]byte, error) {
	family := uintptr(windows.AF_INET)
	if v6 {
		family = windows.AF_INET6
	}
	var size uint32
	var buf []byte
	for tries := 0; ; tries++ {
		var ptr unsafe.Pointer
		if len(buf) > 0 {
			ptr = unsafe.Pointer(&buf[0])
		}
		rc, _, _ := proc.Call(uintptr(ptr), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		if rc == 0 {
			break
		}
		if windows.Errno(rc) != windows.ERROR_INSUFFICIENT_BUFFER || tries >= 5 || size < 4 || size > 64<<20 {
			return nil, windows.Errno(rc)
		}
		buf = make([]byte, size)
	}
	return buf, nil
}

// TCP 返回 AF_INET/AF_INET6 的 TCP_TABLE_EXTENDED_CLASS 全表。
func TCP(v6 bool) ([]byte, error) {
	return fetch(procGetExtendedTcpTable, 5, v6)
}

// UDP 返回 AF_INET/AF_INET6 的 UDP_TABLE_EXTENDED_CLASS 全表。
func UDP(v6 bool) ([]byte, error) {
	return fetch(procGetExtendedUdpTable, 1, v6)
}
