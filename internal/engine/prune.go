package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// PruneState 是旧版清理里一个版本的**如实状态**（五档，不许互折）。
//
// "保留锚点"不是"已删除"，"删除失败"不是"没东西可删"，
// "这家未动"（没有锚可保，整家跳过）也不是任何一种"删完了"。
type PruneState uint8

const (
	// PruneKept：生效版本，保留锚 —— 明确不碰。
	PruneKept PruneState = iota + 1
	// PrunePlanned：dry-run 列出的可删旧版，**没删**。
	PrunePlanned
	// PruneRemoved：走了完整卸位口径（闲置复核 + 隔离 + 撤账），已删除。
	PruneRemoved
	// PruneFailed：删除被拒或失败 —— 原因如实写回，不许折成"没旧版"。
	PruneFailed
	// PruneHeld：这一家整家未动（没有生效锚 / 账没登记 / spec 缺锚点）——
	// "没把握保留对的那个"就不删，这是决定，不是遗漏。
	PruneHeld
)

// String 给机主看的人话。
func (s PruneState) String() string {
	switch s {
	case PruneKept:
		return "保留锚点"
	case PrunePlanned:
		return "可删旧版"
	case PruneRemoved:
		return "已删除"
	case PruneFailed:
		return "删除失败"
	case PruneHeld:
		return "这家未动"
	default:
		return "未知状态"
	}
}

// PruneItem 是清理旧版里一个版本（或一家）的逐条结果。
type PruneItem struct {
	ID, Name, Version, Path string
	Bytes                   int64  // 后端量好的落位占用（量不到为 0 并在 SizeText 明说）
	SizeText                string // "约 X · N 个文件" 或 "未统计完"
	State                   PruneState
	Reason                  string
}

// String 是一条人话结果行（CLI 与界面共用同一份话术，不各算各的）。
func (it PruneItem) String() string {
	size := it.SizeText
	if size == "" {
		size = orDashText("—")
	}
	switch it.State {
	case PruneKept:
		return fmt.Sprintf("%s %s 保留（生效锚点）· %s", it.ID, it.Version, size)
	case PrunePlanned:
		return fmt.Sprintf("%s %s 可删 · %s（未写盘）", it.ID, it.Version, size)
	case PruneRemoved:
		return fmt.Sprintf("%s %s 已删除 · 回收 %s", it.ID, it.Version, size)
	case PruneFailed:
		return fmt.Sprintf("%s %s 删除失败：%s", it.ID, it.Version, it.Reason)
	case PruneHeld:
		return fmt.Sprintf("%s 不清理：%s", it.ID, it.Reason)
	default:
		return fmt.Sprintf("%s %s 未知状态（%d）—— 这条本身就是要报的异常", it.ID, it.Version, it.State)
	}
}

// PruneCounts 把整批结果翻成后端算好的计数（CLI 与界面都不自己数）。
func PruneCounts(items []PruneItem) (kept, planned, removed, failed, held int) {
	for _, it := range items {
		switch it.State {
		case PruneKept:
			kept++
		case PrunePlanned:
			planned++
		case PruneRemoved:
			removed++
		case PruneFailed:
			failed++
		case PruneHeld:
			held++
		}
	}
	return
}

// PruneReclaim 是这批"可删 + 已删"合计的字节数（后端量好的，别让界面自己加）。
func PruneReclaim(items []PruneItem) int64 {
	var sum int64
	for _, it := range items {
		if it.State == PrunePlanned || it.State == PruneRemoved {
			sum += it.Bytes
		}
	}
	return sum
}

// PruneSummary 是整批的一行汇总（CLI 与界面共用，含"部分失败"的如实措辞）。
func PruneSummary(items []PruneItem) string {
	kept, planned, removed, failed, held := PruneCounts(items)
	reclaim := HumanBytes(PruneReclaim(items))
	var parts []string
	if kept > 0 {
		parts = append(parts, fmt.Sprintf("保留 %d 个生效锚", kept))
	}
	if planned > 0 {
		parts = append(parts, fmt.Sprintf("可删 %d 个 / %s", planned, reclaim))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("已删 %d 个 / 回收 %s", removed, reclaim))
	}
	if held > 0 {
		parts = append(parts, fmt.Sprintf("%d 家未动", held))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d 个删除失败", failed))
	}
	line := strings.Join(parts, " · ")
	if line == "" {
		return "账本里没有可清理的旧版。"
	}
	switch {
	case failed > 0 || held > 0:
		return "部分完成（有失败或未动的家）：" + line
	case planned > 0:
		return "预览（未写盘）：" + line
	default:
		return "完成：" + line
	}
}

// PruneHosted 是"清理旧版"的批量位：以**生效版本为保留锚**，
// 一家一家列出（或删除）账本里其余的非生效旧版。
//
// 删除走卸载同一口径（Uninstaller.Uninstall：只删托管版本目录，
// 闲置复核 + 隔离改名 + 撤账，不碰外部共享数据）—— 绝不另起一条"快删"暗路。
// 没有生效锚、账/spec 对不上的家**整家跳过**（PruneHeld）：宁可少删，不可错锚。
// dryRun=true 一个字节不写；ids 为空 = 账本里全部已托管的家。
// report 每条完成即回调（可为 nil）；账本读不动才回 error。
func PruneHosted(root string, ids []string, dryRun bool, report func(PruneItem)) ([]PruneItem, error) {
	return pruneHosted(root, UninstallSlot(root), ids, dryRun, report)
}

// pruneHosted 是 PruneHosted 的可注入口（判据塞假进程查杀器）。
func pruneHosted(root string, u Uninstaller, ids []string, dryRun bool, report func(PruneItem)) ([]PruneItem, error) {
	if root == "" {
		return nil, fmt.Errorf("清理旧版需要数据根（空根无从定位版本目录）")
	}
	book, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return nil, err
	}
	wants := make([]string, 0, len(book.Entries))
	if len(ids) == 0 {
		for id, e := range book.Entries {
			if e != nil && len(e.Versions) != 0 {
				wants = append(wants, id)
			}
		}
	} else {
		seen := map[string]bool{}
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				wants = append(wants, id)
			}
		}
	}
	sort.Strings(wants)

	var out []PruneItem
	emit := func(it PruneItem) {
		if report != nil {
			report(it)
		}
		out = append(out, it)
	}
	for _, id := range wants {
		e := book.Entries[id]
		if e == nil || len(e.Versions) == 0 {
			emit(PruneItem{ID: id, State: PruneHeld,
				Reason: "账本没有登记这一家的托管版本，无从知道删哪个"})
			continue
		}
		s, ok := spec.Get(id)
		if !ok {
			emit(PruneItem{ID: id, State: PruneHeld,
				Reason: id + " 没有登记 spec，卸位口径不认得它的家"})
			continue
		}
		anchor := strings.TrimSpace(e.ActiveVersion)
		switch {
		case anchor == "":
			emit(PruneItem{ID: id, Name: s.NameCN, State: PruneHeld,
				Reason: "没有认定生效版本，没有保留锚 —— 整家不动"})
			continue
		case !slices.Contains(e.Versions, anchor):
			emit(PruneItem{ID: id, Name: s.NameCN, State: PruneHeld,
				Reason: "生效版 " + anchor + " 不在落位记录里，锚点不可信 —— 整家不动"})
			continue
		}
		kb, ktext := installSize(root, id, anchor)
		emit(PruneItem{ID: id, Name: s.NameCN, Version: anchor,
			Path:  dataroot.VersionDirIn(root, id, anchor),
			Bytes: kb, SizeText: ktext, State: PruneKept})
		rest := append([]string(nil), e.Versions...)
		sort.Strings(rest)
		for _, v := range rest {
			if v == anchor {
				continue
			}
			it := PruneItem{ID: id, Name: s.NameCN, Version: v,
				Path: dataroot.VersionDirIn(root, id, v)}
			it.Bytes, it.SizeText = installSize(root, id, v)
			switch {
			case dryRun:
				it.State = PrunePlanned
			default:
				if _, err := u.Uninstall(id, v, id+"@"+v); err != nil {
					it.State, it.Reason = PruneFailed, err.Error()
				} else {
					it.State = PruneRemoved
				}
			}
			emit(it)
		}
	}
	return out, nil
}
