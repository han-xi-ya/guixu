// Package pathinfo identifies Windows filesystem redirections.
package pathinfo

import (
	"io/fs"
	"syscall"
)

// Plain reports whether Lstat identified an ordinary, non-reparse-point entry.
func Plain(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
