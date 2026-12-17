package engine

import (
	"fmt"
	"sort"
	"strings"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// UpgradeState 是批量升级里一家的**如实状态**（六档，不许互折）。
//
// 红线 A1/A2 的批量版："检查失败"不是"已是最新"，"装到一半失败"不是"没升级"，
// "不支持"也不是任何一种"最新"；整批结果由逐条状态拼出来，不演成全成功。
type UpgradeState uint8

const (
	// UpgradeLatest：查过了，没有比生效版更新的版本。
	UpgradeLatest UpgradeState = iota + 1
	// UpgradePlanned：dry-run 定出了目标版，**没装**。
	UpgradePlanned
	// UpgradeInstalled：走完完整装链落位成功，并已认定生效。
	UpgradeInstalled
	// UpgradeUnsupported：结构上不支持更新检查（不是失败，也不是"最新"）。
	UpgradeUnsupported
	// UpgradeCheckFailed：查上游失败 —— 不许折成"已是最新"。
	UpgradeCheckFailed
	// UpgradeFailed：查到新版，但完整装链（官方摘要校验 / 落位复核）失败。
	UpgradeFailed
)

// String 给机主看的人话。
func (s UpgradeState) String() string {
	switch s {
	case UpgradeLatest:
		return "已是最新"
	case UpgradePlanned:
		return "计划升级"
	case UpgradeInstalled:
		return "已升级"
	case UpgradeUnsupported:
		return "不支持更新检查"
	case UpgradeCheckFailed:
		return "检查失败"
	case UpgradeFailed:
		return "升级失败"
	default:
		return "未知状态"
	}
}

// UpgradeItem 是批量升级里一家的逐条结果。
type UpgradeItem struct {
	ID     string
	From   string // 检查时的生效版本（空 = 没认定过）
	To     string // 目标新版（仅"计划/已装/失败"时非空）
	State  UpgradeState
	Reason string
	Plan   *InstallPlan // 只有真装成才带（含 Files / HostedBytes，后端量好的数）
}

// Failed 说这一条算不算"没成"（部分失败计数用它，不靠人读状态词）。
func (it UpgradeItem) Failed() bool {
	return it.State == UpgradeCheckFailed || it.State == UpgradeFailed
}

// String 是一家人话结果行（CLI 与界面共用同一份话术，不各算各的）。
func (it UpgradeItem) String() string {
	arrow := orDashText(it.From) + " → " + it.To
	switch it.State {
	case UpgradeInstalled:
		line := fmt.Sprintf("%s 已升级 %s：%d 个文件 / %s，已认定生效",
			it.ID, arrow, it.Plan.Files, HumanBytes(it.Plan.HostedBytes))
		return withReason(line, it.Reason)
	case UpgradePlanned:
		return withReason(fmt.Sprintf("%s 计划升级 %s（dry-run，未装）", it.ID, arrow), it.Reason)
	case UpgradeLatest:
		return withReason(fmt.Sprintf("%s 已是最新（%s）", it.ID, orDashText(it.From)), it.Reason)
	case UpgradeUnsupported:
		return fmt.Sprintf("%s 不支持更新检查：%s", it.ID, it.Reason)
	case UpgradeCheckFailed:
		return fmt.Sprintf("%s 检查失败：%s", it.ID, it.Reason)
	case UpgradeFailed:
		return fmt.Sprintf("%s 升级失败（%s）：%s", it.ID, arrow, it.Reason)
	default:
		return fmt.Sprintf("%s 未知状态（%d）—— 这条本身就是要报的异常", it.ID, it.State)
	}
}

func orDashText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func withReason(line, reason string) string {
	if reason == "" {
		return line
	}
	return line + " · " + reason
}

// UpgradeHosted 是"一键升级"的批量位：对给定的家（id → 检查时的生效版本）逐家查上游，
// 可升的**每家都走完整装链**（取数 → 官方摘要校验 → 解包 → 落位 → 记账）——
// 批量绝不降校验，也不许有"跳过校验"的暗开关（红线 A2）。
//
// 装成之后自动把生效认定切到新版（升级前认定过生效的才切；没认定的家继续不认定 ——
// 生效是机主的决定，批量不代答）。dryRun=true 只出计划，一个字节不写。
// report 每家完成即回调一次（可为 nil）；返回切片按 id 定序，逐条带真状态。
func UpgradeHosted(h *Host, targets map[string]string, dryRun bool, report func(UpgradeItem)) []UpgradeItem {
	ids := make([]string, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	updater := Updater{H: h}
	out := make([]UpgradeItem, 0, len(ids))
	for _, id := range ids {
		active := strings.TrimSpace(targets[id])
		it := UpgradeItem{ID: id, From: active}
		s, ok := spec.Get(id)
		switch {
		case !ok:
			it.State = UpgradeUnsupported
			it.Reason = id + " 没有登记 spec，无从知道上游在哪"
		default:
			res, err := updater.Check(id, active)
			switch {
			case err != nil:
				it.State, it.Reason = UpgradeCheckFailed, err.Error()
			case res.Kind == UpdateFailed:
				it.State, it.Reason = UpgradeCheckFailed, res.Reason
			case res.Kind == UpdateUnsupported:
				it.State, it.Reason = UpgradeUnsupported, res.Reason
			case res.Kind == UpdateNone:
				it.State, it.Reason = UpgradeLatest, res.Reason
			case res.Kind == UpdateAvailable:
				it.To, it.Reason = res.Version, res.Reason
				it.State = upgradeInstall(h, s, active, res.Version, dryRun, &it)
			default:
				it.State, it.Reason = UpgradeCheckFailed,
					fmt.Sprintf("更新检查给了非法结论（%d）", res.Kind)
			}
		}
		if report != nil {
			report(it)
		}
		out = append(out, it)
	}
	return out
}

// upgradeInstall 装某一家并认定生效；失败原因写回 it.Reason。
func upgradeInstall(h *Host, s spec.Spec, active, version string, dryRun bool, it *UpgradeItem) UpgradeState {
	if dryRun {
		return UpgradePlanned
	}
	plan, err := h.Install(s, version, false)
	if err != nil {
		it.Reason = err.Error()
		return UpgradeFailed
	}
	// 装好 ≠ 生效：只有升级前就认定过生效版的才自动切新版（生效是决定，不是副作用）。
	if active != "" && active != plan.Version {
		var err error
		if s.Quirks.SharedProfile != "" {
			err = SelectLocalVersion(h.OwnRoot, s.ID, plan.Version)
		} else {
			err = ledger.SetOwnActive(h.OwnRoot, s.ID, plan.Version, "一键升级自动认定")
		}
		if err != nil {
			it.Reason = fmt.Sprintf("已落位 %s，但生效认定失败：%v", plan.Version, err)
			return UpgradeFailed
		}
	}
	it.Plan = plan
	return UpgradeInstalled
}

// UpgradeSummary 是整批的一行汇总（CLI 与界面共用同一份措辞）：
// 计数一律从 UpgradeCounts 来，部分失败绝不写成"全成"（红线 A1）。
func UpgradeSummary(items []UpgradeItem) string {
	installed, planned, latest, unsupported, failed := UpgradeCounts(items)
	line := fmt.Sprintf("共 %d 家：已升级 %d · 计划 %d · 已是最新 %d · 不支持 %d · 失败 %d",
		len(items), installed, planned, latest, unsupported, failed)
	switch {
	case failed > 0:
		return "部分失败（" + fmt.Sprintf("%d 家没成）", failed) + " —— " + line
	case planned > 0:
		return "预览（dry-run，未装）：" + line
	default:
		return "完成：" + line
	}
}

// UpgradeCounts 把整批结果翻成后端算好的计数（CLI 与界面都不自己数）。
func UpgradeCounts(items []UpgradeItem) (installed, planned, latest, unsupported, failed int) {
	for _, it := range items {
		switch it.State {
		case UpgradeInstalled:
			installed++
		case UpgradePlanned:
			planned++
		case UpgradeLatest:
			latest++
		case UpgradeUnsupported:
			unsupported++
		default:
			failed++
		}
	}
	return
}
