//go:build windows

package taskbartb

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Migration 是一次搬家说清楚的全部事实（空结构 = 没东西可搬）。
type Migration struct {
	// Moved 是搬进落位树的文件名。
	Moved []string
	// Kept 是新家已有同名文件、留下老副本没动的文件名（以新家为准）。
	Kept []string
	// Stopped 是因搬家停掉的老路径实例数。
	Stopped int
	// Restarted 表示停完之后已按新路径重新拉起。
	Restarted bool
	// OldRemains 表示老目录没删干净（里头还有归墟不认识的东西）。
	OldRemains bool
}

// Empty 判这次有没有真动过东西。
func (g Migration) Empty() bool {
	return len(g.Moved) == 0 && len(g.Kept) == 0 && g.Stopped == 0 && !g.OldRemains
}

// Migrate 把 2026-12-16 裁定前的老释放位 `<root>/taskbartb/` 搬进落位树
// `<root>/versions/taskbartb/<版本>/`：exe、ini、log 逐文件改名迁移，
// 机主调好的配置一个字节都不丢。幂等：老目录不在就直接返回空结果。
//
// 在跑的老路径实例先停（不停的话 rename 撞 sharing violation，
// 而且旧路径的进程此后归墟按新路径认不到）；停成功后按新路径原样拉起，
// 任务栏效果不间断（升级那一刻会闪一次，如实入账）。
//
// 纪律：
//   - 新家已有同名文件 → 以新家为准，老副本留在原地不覆盖（Kept 里点名），
//     由机主自己裁——归墟不替他做删配置的决定（红线 A4 同族）；
//   - 老目录里剩下没搬空 → 目录留着并在 OldRemains 里明说，不硬删；
//   - 全程失败如实上抛，不留半截：搬一半时已挪走的文件不回滚（每一步都是
//     原子 rename，任何时刻重跑本函数都能接着搬完）。
func (m *Manager) Migrate() (Migration, error) {
	var g Migration
	old := OldDir(m.Root)
	entries, err := os.ReadDir(old)
	if errors.Is(err, os.ErrNotExist) {
		return g, nil // 没有老家：多半是全新数据根，什么都不用做
	}
	if err != nil {
		return g, fmt.Errorf("taskbartb: 读老释放目录失败：%w", err)
	}

	// 先停老路径的实例（枚举坏了不拦搬家：文件多半没被占用，起不动是后话）。
	if pids, ferr := m.findFn(filepath.Join(old, FileName)); ferr == nil {
		for _, pid := range pids {
			if _, serr := m.stopFn(pid); serr != nil {
				return g, fmt.Errorf("taskbartb: 停老路径实例 PID %d 失败：%w", pid, serr)
			}
			g.Stopped++
		}
	}

	if err := os.MkdirAll(Dir(m.Root), 0o700); err != nil {
		return g, fmt.Errorf("taskbartb: 建落位目录失败：%w", err)
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			g.OldRemains = true // 子目录/链接之类的意外形状：不猜，留着让机主看
			continue
		}
		name := e.Name()
		from := filepath.Join(old, name)
		to := filepath.Join(Dir(m.Root), name)
		if _, serr := os.Stat(to); serr == nil {
			if name == FileName {
				// 新家已有 exe：字节一致（都是嵌入副本）就把老的当重复删掉，
				// 不一致才留下来——这种分歧必须让机主看见。
				if sameBytes(from, to) {
					if rerr := os.Remove(from); rerr == nil {
						g.Moved = append(g.Moved, name+"（与嵌入字节相同，老副本已删）")
						continue
					}
				}
			}
			g.Kept = append(g.Kept, name)
			continue
		}
		if rerr := os.Rename(from, to); rerr != nil {
			return g, fmt.Errorf("taskbartb: 搬 %s 进落位树失败（文件可能正被占用）：%w", name, rerr)
		}
		g.Moved = append(g.Moved, name)
	}

	if len(g.Moved) != 0 {
		if err := RecordPlacement(m.Root); err != nil {
			return g, err
		}
	}
	if g.Stopped > 0 {
		// 老目录没带 exe 上来（只剩配置）或新家还空着：先按嵌入字节补落位再起。
		if _, err := Extract(m.Root); err != nil {
			return g, err
		}
		if _, err := m.startFn(ExePath(m.Root)); err != nil {
			return g, fmt.Errorf("taskbartb: 已搬进落位树并停了旧实例，但按新路径重启失败（去任务栏透明页手动启动）：%w", err)
		}
		g.Restarted = true
	}
	if rerr := os.Remove(old); rerr != nil {
		if !errors.Is(rerr, fs.ErrNotExist) {
			g.OldRemains = true // 目录没空或被占着，不硬删（见上）
		}
	}
	return g, nil
}

func sameBytes(a, b string) bool {
	da, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b)
	return err == nil && bytes.Equal(da, db)
}
