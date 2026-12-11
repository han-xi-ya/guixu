//go:build windows

// Package filelock 是**跨进程文件锁**：归墟平台层的一个零件。
//
// 为什么要有它：单实例不能只靠一枚命名互斥体。命名互斥体随**句柄**生死，
// 而文件锁**落在磁盘上** —— 两个进程用不同权限上下文（管理员 / 普通用户）
// 打开同一个锁文件时，句柄互斥体看不见对方，文件锁看得见。
// ⇒ 单实例的第一重保险是命名互斥体（快），第二重保险是本包（稳）。
//
// 机制：CreateFile 以 dwShareMode=0（独占打开）打开锁文件，随后对 [0,1)
// 字节区间加排他锁。两者任一失败即判"锁被占着"。
//
// **为什么独占打开 + 区间加锁两道都做**：独占打开挡住"顺手读一下锁文件"
// 的人；区间锁挡住"先打开后加锁"的竞态。两道都在，锁才靠得住。
//
// 口径（红线 A2 的同一条纪律）：上层只许问"锁着没有"，
// 不许看见 Win32 错误码 —— 所以共享冲突与区间冲突**归一**成同一个 ErrHeld。
package filelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ErrHeld 表示**锁已被别人占着**。
//
// 上层拿它判"有没有人在占"，不许去分辨是共享冲突（ERROR_SHARING_VIOLATION）
// 还是区间冲突（ERROR_LOCK_VIOLATION）—— 那两个错误码是本包的内部细节。
var ErrHeld = errors.New("文件锁已被占着")

// Lock 是一次成功的跨进程文件锁。
//
// **零值不可用**：必须由 Acquire 造出来。
type Lock struct {
	path       string
	file       windows.Handle
	overlapped windows.Overlapped
}

// Path 返回锁文件路径。
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Acquire 抢 path 上的跨进程独占锁。
//
// 抢不到时返回**包装了 ErrHeld 的错误**（errors.Is 可判），
// 其余失败（路径不合法、目录建不了、磁盘错误）原样上抛。
//
// 锁文件会被**留在原地**（只清内容，不删文件）：删文件会造出
// "A 删了文件、B 的锁还挂在已被删的 inode 上"这种经典竞态。
func Acquire(path string) (*Lock, error) {
	if path == "" {
		return nil, errors.New("锁文件路径不能为空")
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("准备锁文件目录失败（%s）：%w", dir, err)
		}
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("锁文件路径不合法（%s）：%w", path, err)
	}

	// dwShareMode = 0：别人连打开都打不开 ⇒ 独占语义先由共享模式挡一道。
	file, err := windows.CreateFile(name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0)
	if err != nil {
		if isHeldErr(err) {
			return nil, fmt.Errorf("%w：%s", ErrHeld, path)
		}
		return nil, fmt.Errorf("打开锁文件失败（%s）：%w", path, err)
	}

	// OVERLAPPED 的偏移恒为 0 ⇒ 锁住的是 [0,1) 这一个字节。
	// 句柄不是 FILE_FLAG_OVERLAPPED 打开的 ⇒ 这是同步调用，OVERLAPPED 只当参数用。
	ol := windows.Overlapped{}
	if err := windows.LockFileEx(file,
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &ol); err != nil {
		windows.CloseHandle(file)
		if isHeldErr(err) {
			return nil, fmt.Errorf("%w：%s", ErrHeld, path)
		}
		return nil, fmt.Errorf("加文件锁失败（%s）：%w", path, err)
	}

	return &Lock{path: path, file: file, overlapped: ol}, nil
}

// Release 放锁。**可重复调用**（第二次起返回 nil）。
func (l *Lock) Release() error {
	if l == nil || l.file == 0 {
		return nil
	}
	var errs []error
	if err := windows.UnlockFileEx(l.file, 0, 1, 0, &l.overlapped); err != nil {
		errs = append(errs, fmt.Errorf("解锁失败（%s）：%w", l.path, err))
	}
	if err := windows.CloseHandle(l.file); err != nil {
		errs = append(errs, fmt.Errorf("关闭锁文件失败（%s）：%w", l.path, err))
	}
	l.file = 0
	return errors.Join(errs...)
}

// isHeldErr 判"锁被占着"的两种内部错误码。
func isHeldErr(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
