package ledger

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/filelock"
	"guixu/internal/platform/windows/pathinfo"
)

// WithOwnWrite serializes production mutations of the ledger and placement tree
// for one data root, including across processes. A busy root fails immediately.
func WithOwnWrite(root string, fn func(*OwnLedger) error) error {
	if root == "" {
		return errors.New("归墟数据根未指定")
	}
	lock, err := filelock.Acquire(OwnLedgerPath(root) + ".lock")
	if err != nil {
		return fmt.Errorf("不能修改归墟自己的账：%w", err)
	}
	defer lock.Release()

	// 中断恢复：锁到手，还躺着的 ".writing" **普通文件**只可能来自上次被打断的
	// 写账（正式账靠原子改名完好无损）。回收它，否则半态会把账本链永久卡死在
	// "临时账本路径不为空"上。只认普通文件：别的形状不是这条链的残骸。
	staleLedger := OwnLedgerPath(root) + ".writing"
	if fi, lerr := os.Lstat(staleLedger); lerr == nil && fi.Mode().IsRegular() && pathinfo.Plain(fi) {
		if err := os.Remove(staleLedger); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("清理中断留下的临时账本 %s 失败：%w", staleLedger, err)
		}
	}

	book, err := ReadOwnLedger(root)
	if err != nil {
		return err
	}
	return fn(book)
}

// CommitPlacement publishes a verified staging directory and its receipt.
// Call inside WithOwnWrite. On a ledger write error put the directory back so
// the caller can clean the staging path without touching an existing version.
func (l *OwnLedger) CommitPlacement(root, id, version, staging string, rec TakeoverRecord) error {
	dest := dataroot.VersionDirIn(root, id, version)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return fmt.Errorf("无法复核落位路径 %s：%w", dest, err)
		}
		return fmt.Errorf("落位路径 %s 已存在，不覆盖", dest)
	}
	if err := os.Rename(staging, dest); err != nil {
		return fmt.Errorf("落位改名失败：%w", err)
	}
	l.RecordTakeover(id, version, rec)
	if e := l.Entries[id]; rec.Kind == KindFetch && len(e.Versions) == 1 {
		e.ActiveVersion = version
	}
	if err := l.Write(root); err != nil {
		if rollback := os.Rename(dest, staging); rollback != nil {
			return errors.Join(err, fmt.Errorf("落位 %s 未能回滚：%w", dest, rollback))
		}
		return fmt.Errorf("写账失败，已撤回落位：%w", err)
	}
	return nil
}

// SetOwnActive records the owner's explicit selection under the same write lock.
func SetOwnActive(root, id, version, why string) error {
	return WithOwnWrite(root, func(book *OwnLedger) error {
		if err := book.SetActive(id, version, why); err != nil {
			return err
		}
		return book.Write(root)
	})
}
