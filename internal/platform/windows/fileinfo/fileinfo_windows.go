//go:build windows

// Package fileinfo 是**路径属性与磁盘类型查询**：归墟平台层的一个零件。
//
// 只暴露纯 Go 结果：固定盘判定、属性位（自定义 Attrs 类型）、
// FILE_STANDARD_INFO（逻辑长度/实际占用）。
package fileinfo

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Attrs 是文件属性位的纯 Go 视图。
type Attrs uint32

const (
	// Directory 对应 FILE_ATTRIBUTE_DIRECTORY。
	Directory Attrs = windows.FILE_ATTRIBUTE_DIRECTORY
	// ReparsePoint 对应 FILE_ATTRIBUTE_REPARSE_POINT。
	ReparsePoint Attrs = windows.FILE_ATTRIBUTE_REPARSE_POINT
)

// IsFixed 判定 root（如 "D:\"）是否本机固定磁盘；转换失败按 false + 错误返回。
func IsFixed(root string) (bool, error) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false, err
	}
	return windows.GetDriveType(p) == windows.DRIVE_FIXED, nil
}

// Attributes 返回 path 的属性位。
func Attributes(path string) (Attrs, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return 0, err
	}
	return Attrs(a), nil
}

// Standard 是 FILE_STANDARD_INFO 的纯 Go 视图。
type Standard struct {
	EndOfFile      int64
	AllocationSize int64
	NumberOfLinks  uint32
	DeletePending  bool
	Directory      bool
}

// StandardInfo 打开 path 并读取 FILE_STANDARD_INFO。
//
// 打开与查询失败以 "<path>：<错误>" 报出；UTF16 转换失败原样返回。
func StandardInfo(path string) (Standard, error) {
	var st Standard
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return st, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return st, fmt.Errorf("%s：%w", path, err)
	}
	defer windows.CloseHandle(h)
	var info struct {
		AllocationSize, EndOfFile int64
		NumberOfLinks             uint32
		DeletePending, Directory  byte
		_                         [2]byte
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return st, fmt.Errorf("%s：%w", path, err)
	}
	return Standard{
		EndOfFile:      info.EndOfFile,
		AllocationSize: info.AllocationSize,
		NumberOfLinks:  info.NumberOfLinks,
		DeletePending:  info.DeletePending != 0,
		Directory:      info.Directory != 0,
	}, nil
}
