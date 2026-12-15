package main

import (
	"strings"

	"github.com/vivaui/viva/app"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ui"
)

func wireWorkbenchUpdates(m *ui.Model, inv *app.Invalidator) {
	m.OnCheckUpdates = func(targets map[string]string, report func(id, message, kind string)) {
		go func() {
			source := engine.UpdateSlot()
			for id, active := range targets {
				result, err := source.Check(id, active)
				message, kind := workbenchUpdateMessage(active, result, err)
				inv.Post(func() { report(id, message, kind) })
			}
		}()
	}
	// 一键升级：批量走 engine.UpgradeHosted —— 每家仍过完整装链（官方摘要 +
	// 落位校验），逐条话术与调性都从引擎状态映射（屏面只按档取色），汇总后端算好。
	m.OnUpgradeHosted = func(targets map[string]string, dryRun bool, report func(ui.BatchLine), done func(summary string)) {
		go func() {
			h := engine.DefaultHost()
			items := engine.UpgradeHosted(h, targets, dryRun, func(it engine.UpgradeItem) {
				line := ui.BatchLine{Text: it.String(), Tone: upgradeTone(it.State)}
				inv.Post(func() { report(line) })
			})
			summary := engine.UpgradeSummary(items)
			if notes := repointUpgradedMCP(h.OwnRoot, items); len(notes) > 0 {
				summary += "\n" + strings.Join(notes, "\n")
			}
			inv.Post(func() { done(summary) })
		}()
	}
	// 清理旧版：预览→确认由屏面把闸，引擎按"生效版为锚 + 卸载口径"删；
	// 逐条占用明细与汇总（后端量好的字节）都是成品句，调性从五档状态映射。
	m.OnPruneHosted = func(ids []string, dryRun bool, report func(ui.BatchLine), done func(summary string)) {
		go func() {
			items, err := engine.PruneHosted(dataroot.Root(), ids, dryRun, func(it engine.PruneItem) {
				line := ui.BatchLine{Text: it.String(), Tone: pruneTone(it.State)}
				inv.Post(func() { report(line) })
			})
			if err != nil {
				inv.Post(func() { done("清理旧版没跑起来：" + err.Error()) })
				return
			}
			summary := engine.PruneSummary(items)
			inv.Post(func() { done(summary) })
		}()
	}
}

// upgradeTone / pruneTone：引擎状态 → 面板调性的单源映射。
// "最新/这家未动"是 skip（不用管），"保留锚/不支持"是 info（中性事实）——
// 红线 A1 的批量版：失败绝不折成中性，中性也不伪装成成功。
func upgradeTone(s engine.UpgradeState) string {
	switch s {
	case engine.UpgradeInstalled:
		return "ok"
	case engine.UpgradePlanned:
		return "plan"
	case engine.UpgradeLatest:
		return "skip"
	case engine.UpgradeCheckFailed, engine.UpgradeFailed:
		return "fail"
	}
	return "info" // UpgradeUnsupported
}

func pruneTone(s engine.PruneState) string {
	switch s {
	case engine.PruneRemoved:
		return "ok"
	case engine.PrunePlanned:
		return "plan"
	case engine.PruneFailed:
		return "fail"
	case engine.PruneHeld:
		return "skip"
	}
	return "info" // PruneKept：保留锚是中性事实，不是"跳过坏了"
}

func workbenchUpdateMessage(active string, result engine.UpdateResult, err error) (string, string) {
	if err != nil {
		return "检查失败：" + err.Error(), "fail"
	}
	message := result.Kind.String()
	switch result.Kind {
	case engine.UpdateAvailable:
		if strings.TrimSpace(active) == "" {
			message = "无生效版本，无法比较；上游版本 " + result.Version
		} else {
			message = "可更新：" + active + " → " + result.Version
		}
	case engine.UpdateNone:
		if result.Reason != "" {
			message = "未发现更高版本"
		}
	}
	if result.Reason != "" {
		message += " · " + result.Reason
	}
	return message, updateKind(result.Kind)
}

// updateKind 把引擎结论折成屏面汇总用的封闭词表。
func updateKind(k engine.UpdateKind) string {
	switch k {
	case engine.UpdateAvailable:
		return "available"
	case engine.UpdateNone:
		return "none"
	case engine.UpdateFailed:
		return "fail" // 话术是"检查失败"，汇总档必须同为失败（红线 A1）
	}
	return "other" // 不支持/未知档：如实计入"其他"，不冒充"最新"也不冒充失败
}
