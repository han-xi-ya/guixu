package engine

import (
	"fmt"
	"time"

	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// 本文件是**运行时长面**：回答"这一版此刻在跑的话，跑了多久"。
//
// # 纪律（切片 3 点名）
//
// 启动时刻读不到就**留空** —— "0 分钟"是编的：进程可能起了 3 天，
// 只是我们没权限查它的创建时间（procinfo 对系统保护进程报 ErrAccessDenied）。
// 留空让界面整件不实例化这一格，比画一个假的档位诚实（红线 A2 同族）。

// UptimeText 把"从 since 到 now"说成人话档位：
//
//	<1 分 / N 分 / N 小时 M 分 / N 天 M 小时
//
// 整点处省掉零头（恰好 4 小时 → "4 小时"，不是 "4 小时 0 分"）。
// since 为零值（没读到启动时刻）或在未来（时钟往回跳过）→ 返回空串，**不许编**。
func UptimeText(since time.Time, now time.Time) string {
	if since.IsZero() {
		return ""
	}
	d := now.Sub(since)
	if d < 0 {
		return ""
	}
	switch {
	case d < time.Minute:
		return "<1 分"
	case d < time.Hour:
		return fmt.Sprintf("%d 分", int64(d/time.Minute))
	case d < 24*time.Hour:
		h := int64(d / time.Hour)
		m := int64((d % time.Hour) / time.Minute)
		if m == 0 {
			return fmt.Sprintf("%d 小时", h)
		}
		return fmt.Sprintf("%d 小时 %d 分", h, m)
	default:
		day := int64(d / (24 * time.Hour))
		h := int64((d % (24 * time.Hour)) / time.Hour)
		if h == 0 {
			return fmt.Sprintf("%d 天", day)
		}
		return fmt.Sprintf("%d 天 %d 小时", day, h)
	}
}

var runningSnapshot = procinfo.FindByName

func runningVersions(root string, s spec.Spec, book *ledger.OwnLedger) map[string]time.Time {
	entry := book.Entries[s.ID]
	if entry == nil || len(entry.Versions) == 0 {
		return nil
	}
	ps, err := runningSnapshot(s.Process.Exe)
	if err != nil || len(ps) == 0 {
		return nil
	}
	state := (LocalProcess{OwnRoot: root}).classifyInstances(s, book, ProcessPresence{Active: entry.ActiveVersion}, ps)
	starts := make(map[string]time.Time)
	for _, i := range state.Instances {
		if i.Origin != "本地" {
			continue
		}
		if _, multiple := starts[i.Version]; multiple {
			// 同版多实例确实在跑，但没有唯一的启动时刻。
			starts[i.Version] = time.Time{}
		} else {
			starts[i.Version] = i.Process.StartedAt
		}
	}
	return starts
}
