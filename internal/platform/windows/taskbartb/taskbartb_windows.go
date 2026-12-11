//go:build windows

// Package taskbartb 是内置 TaskbarTB（任务栏透明工具）的平台层门面。
//
// 机主裁定（2026-12-11）：TaskbarTB 作为**内置功能**接入而不是托管软件——
// exe 字节随归墟产物走（go:embed），首次使用时释放到数据根
// `<root>/taskbartb/TaskbarTB.exe`，归墟按路径认进程做启停。
// 配置写回（方案 B）已接线：归墟直接读写释放目录的 TaskbarTB.ini，
// 键位/编码/换行以机主实测样本为准，见 config_windows.go。
//
// 字节固定纪律：嵌入的 exe 来自机主提供的 docs/TaskbarTB.exe（PE32+ GUI
// x64，文件版本 1.52.0.0），一个字节都不许改；TestEmbeddedExeBytes 钉死其摘要。
package taskbartb

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

// exe 是嵌入的 TaskbarTB.exe 全量字节。
//
//go:embed TaskbarTB.exe
var exe []byte

const (
	// Subdir 是数据根下的释放目录名。
	Subdir = "taskbartb"
	// FileName 是释放出的可执行文件名（也是进程表匹配的镜像名口径）。
	FileName = "TaskbarTB.exe"
)

// EmbeddedSHA256 返回嵌入字节的 SHA-256（十六进制小写）。
// 门禁与测试用它核对"产物里带出去的正是机主给的那一份"。
func EmbeddedSHA256() string {
	return fmt.Sprintf("%x", sha256.Sum256(exe))
}

// EmbeddedBytes 返回嵌入字节的只读视图（长度即体积，UI 不自己算数）。
func EmbeddedBytes() int { return len(exe) }

// Dir 返回数据根下的 TaskbarTB 目录（不保证已存在）。
func Dir(root string) string { return filepath.Join(root, Subdir) }

// ExePath 返回释放目标的完整路径 `<root>/taskbartb/TaskbarTB.exe`。
func ExePath(root string) string { return filepath.Join(Dir(root), FileName) }

// IniPath 返回释放目录里配置文件的完整路径 `<root>/taskbartb/TaskbarTB.ini`。
func IniPath(root string) string { return filepath.Join(Dir(root), IniFileName) }

// Extract 把嵌入字节释放到数据根下，返回落点路径。幂等：
//
//   - 现有文件与嵌入字节一致 → 原样返回，**不重写**（mtime 不动；运行中的
//     文件被重写会撞 sharing violation，不重写同时避开这个坑）；
//   - 缺失或被改动过 → 重写修复（临时文件 + rename 原子落位，不留半截产物）。
//
// 失败如实返回错误，不假装释放成功。
func Extract(root string) (string, error) {
	path := ExePath(root)
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, exe) {
		return path, nil
	}
	dir := Dir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("taskbartb: 建释放目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(dir, FileName+"-*.writing")
	if err != nil {
		return "", fmt.Errorf("taskbartb: 建临时文件失败：%w", err)
	}
	defer os.Remove(tmp.Name()) // 成功 rename 后此处是 no-op
	if _, err := tmp.Write(exe); err != nil {
		tmp.Close()
		return "", fmt.Errorf("taskbartb: 写入失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("taskbartb: 关闭临时文件失败：%w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", fmt.Errorf("taskbartb: 释放落位失败（文件可能正被运行中的实例占用）：%w", err)
	}
	return path, nil
}
