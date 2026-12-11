package main

import (
	"strings"

	"github.com/vivaui/viva/app"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ui"
)

func wireWorkbenchUpdates(m *ui.Model, inv *app.Invalidator) {
	m.OnCheckUpdates = func(targets map[string]string, report func(id, message string)) {
		go func() {
			source := engine.UpdateSlot()
			for id, active := range targets {
				result, err := source.Check(id, active)
				message := workbenchUpdateMessage(active, result, err)
				inv.Post(func() { report(id, message) })
			}
		}()
	}
	// 一键升级：批量走 engine.UpgradeHosted —— 每家仍过完整装链（官方摘要 +
	// 落位校验），逐条成品句与汇总都在后端算好，屏面只贴文本。
	m.OnUpgradeHosted = func(targets map[string]string, dryRun bool, report func(message string), done func(summary string)) {
		go func() {
			h := engine.DefaultHost()
			items := engine.UpgradeHosted(h, targets, dryRun, func(it engine.UpgradeItem) {
				line := it.String()
				inv.Post(func() { report(line) })
			})
			summary := engine.UpgradeSummary(items)
			inv.Post(func() { done(summary) })
		}()
	}
	// 清理旧版：预览→确认由屏面把闸，引擎按"生效版为锚 + 卸载口径"删；
	// 逐条占用明细与汇总（后端量好的字节）都是成品句。
	m.OnPruneHosted = func(ids []string, dryRun bool, report func(message string), done func(summary string)) {
		go func() {
			items, err := engine.PruneHosted(dataroot.Root(), ids, dryRun, func(it engine.PruneItem) {
				line := it.String()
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

func workbenchUpdateMessage(active string, result engine.UpdateResult, err error) string {
	if err != nil {
		return "检查失败：" + err.Error()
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
	return message
}
