//go:build windows

// Package taskbartb 是内置 TaskbarTB（任务栏透明工具）的平台层门面。
//
// 机主裁定（2026-12-11）：TaskbarTB 作为**内置功能**接入而不是托管软件——
// exe 字节随归墟产物走（go:embed），归墟按路径认进程做启停。
// 机主裁定（2026-12-16）：释放位进落位树 `<root>/versions/taskbartb/<版本>/`，
// 与托管软件同一棵树、同一套账（spec 登记 Hidden + 落位凭据），不再在数据根
// 下单独挂目录；老释放位 `<root>/taskbartb/` 由 Manager.Migrate 一次性搬入。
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
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"guixu/internal/ledger"
)

// exe 是嵌入的 TaskbarTB.exe 全量字节。
//
//go:embed TaskbarTB.exe
var exe []byte

const (
	// Subdir 是落位树里的软件标识目录名（versions/<Subdir>/<版本>，spec 同源登记，Hidden）。
	Subdir = "taskbartb"
	// Version 是嵌入 exe 的文件版本，也就是落位路径里的版本段。
	Version = "1.52.0.0"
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

// Dir 返回内置副本在落位树里的目录 <root>/versions/taskbartb/<版本>（不保证已存在）。
func Dir(root string) string { return filepath.Join(root, "versions", Subdir, Version) }

// RelDir 是落位目录相对数据根的人话写法（界面文案单源，装配层不自己拼）。
func RelDir() string { return filepath.Join("versions", Subdir, Version) }

// OldDir 是 2026-12-16 裁定前的老释放位（数据根下直接挂），只供迁移认路。
func OldDir(root string) string { return filepath.Join(root, Subdir) }

// ExePath 返回释放目标的完整路径 `<root>/versions/taskbartb/<版本>/TaskbarTB.exe`。
func ExePath(root string) string { return filepath.Join(Dir(root), FileName) }

// IniPath 返回释放目录里配置文件的完整路径（同目录的 TaskbarTB.ini）。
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

// RecordPlacement 把"内嵌字节落在 versions/taskbartb/<版本>/"这笔账记进归墟自己的账。
//
// 为什么必须记：落位树里躺着一家没登记的目录，own-layout 与 own-ledger-truth
// 两条判据都会红（版本目录必须既有 spec 又有条目）。凭据按 adopt 形状写
// （它不是从上游下载来的，来源是内嵌字节），来源目录一栏写嵌入字节的摘要，
// 日后说不出"还是不是当初那份"就是这个坑（红线 B5）。
//
// 幂等：账里已经记着一模一样的一笔就不重写账本（mtime 不动）。
// 记不动如实报错，不假装释放成功——宁可不写文件也不留下对不上账的目录。
func RecordPlacement(root string) error {
	return ledger.WithOwnWrite(root, func(book *ledger.OwnLedger) error {
		files, size, err := countTree(Dir(root))
		if err != nil {
			return fmt.Errorf("taskbartb: 数落位文件失败：%w", err)
		}
		sum := EmbeddedSHA256()
		rec := ledger.TakeoverRecord{
			Kind:      ledger.KindAdopt,
			FromDir:   "embedded:" + sum,
			ZipSHA256: sum,
			ExeSHA256: sum,
			Files:     files,
			Bytes:     size,
			At:        time.Now().Format(time.RFC3339),
		}
		e := book.Entry(Subdir)
		// 已记过同一份嵌入字节 → 不动账。Files/Bytes 是落位那一刻的快照：
		// TaskbarTB 会在同目录写日志，拿当下字节数比会叫每次启动都重账本。
		if old, ok := e.Takeovers[Version]; ok && old.ExeSHA256 == rec.ExeSHA256 {
			return nil
		}
		book.RecordTakeover(Subdir, Version, rec)
		if e.ActiveVersion == "" {
			if err := book.SetActive(Subdir, Version, "内置副本：随归墟产物嵌入的唯一版本"); err != nil {
				return fmt.Errorf("taskbartb: 认定生效版本失败：%w", err)
			}
		}
		return book.Write(root)
	})
}

// countTree 数目录里的普通文件数与总字节数（口径同 engine.CountTree，
// 但平台层不许 import 引擎——依赖方向判据卡的正是这条）。
func countTree(dir string) (int, int64, error) {
	var files int
	var bytes int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		files++
		bytes += info.Size()
		return nil
	})
	return files, bytes, err
}
