package ui

import (
	"testing"

	"guixu/internal/ledger"
)

// TestBatchPreviewReachesConfirmGate 钉住"预览 → 待确认 → 真执行"的状态流转。
// 回归：曾经 done 回调无论 dryRun 与否都置 batchDone，导致预览完直接进结果态、
// 「确认执行升级」按钮永不出现，一键升级/清理旧版卡在计划动不了。
func TestBatchPreviewReachesConfirmGate(t *testing.T) {
	m := NewModel()
	m.own = &ledger.OwnLedger{Entries: map[string]*ledger.OwnEntry{
		"demo": {Versions: []string{"1.0", "1.1"}, ActiveVersion: "1.0"},
	}}
	var sawDry, sawReal bool
	m.OnUpgradeHosted = func(_ map[string]string, dryRun bool, report func(BatchLine), done func(string)) {
		if dryRun {
			sawDry = true
			report(BatchLine{Text: "计划升级 demo 1.0 → 1.1", Tone: "plan"})
			done("预览：1 家")
			return
		}
		sawReal = true
		report(BatchLine{Text: "已装 demo 1.1", Tone: "ok"})
		done("已升级 1 家")
	}

	m.startBatchPreview(&m.upgradeFlow, true)
	if !sawDry {
		t.Fatal("预览未触发 OnUpgradeHosted(dryRun=true)")
	}
	if m.upgradeFlow.stage != batchConfirming {
		t.Fatalf("预览跑完应进待确认(batchConfirming)，实为 stage=%d——确认钮不会出现", m.upgradeFlow.stage)
	}

	m.runBatchConfirmed(&m.upgradeFlow, true)
	if !sawReal {
		t.Fatal("确认后未触发真执行(dryRun=false)")
	}
	if m.upgradeFlow.stage != batchDone {
		t.Fatalf("真执行完应进结果态(batchDone)，实为 stage=%d", m.upgradeFlow.stage)
	}
}

// TestBatchPreviewReachesConfirmGatePrune 同样钉住"清理旧版"：预览完必须进待确认，
// 否则「确认删除旧版」按钮不出现、清理卡在计划动不了（与一键升级共用 runBatch.done）。
func TestBatchPreviewReachesConfirmGatePrune(t *testing.T) {
	m := NewModel()
	m.own = &ledger.OwnLedger{Entries: map[string]*ledger.OwnEntry{
		"demo": {Versions: []string{"1.0", "1.1"}, ActiveVersion: "1.1"},
	}}
	var sawDry, sawReal bool
	m.OnPruneHosted = func(_ []string, dryRun bool, report func(BatchLine), done func(string)) {
		if dryRun {
			sawDry = true
			report(BatchLine{Text: "demo 1.0 可删 · 回收 3.0 MiB", Tone: "plan"})
			done("预览：1 个旧版可删")
			return
		}
		sawReal = true
		report(BatchLine{Text: "demo 1.0 已删除", Tone: "ok"})
		done("已清理 1 个旧版")
	}

	m.startBatchPreview(&m.pruneFlow, false)
	if !sawDry {
		t.Fatal("清理预览未触发 OnPruneHosted(dryRun=true)")
	}
	if m.pruneFlow.stage != batchConfirming {
		t.Fatalf("清理预览完应进待确认(batchConfirming)，实为 stage=%d——「确认删除旧版」钮不会出现", m.pruneFlow.stage)
	}

	m.runBatchConfirmed(&m.pruneFlow, false)
	if !sawReal {
		t.Fatal("确认后未触发真删除(dryRun=false)")
	}
	if m.pruneFlow.stage != batchDone {
		t.Fatalf("真删除完应进结果态(batchDone)，实为 stage=%d", m.pruneFlow.stage)
	}
}

// TestBatchSectionDrawsConfirmButton 端到端确认：预览态下「确认执行升级」这颗钮
// 必须出现在命中区（此前 bug 下它从不出现）。
func TestBatchSectionDrawsConfirmButton(t *testing.T) {
	m := NewModel()
	m.own = &ledger.OwnLedger{Entries: map[string]*ledger.OwnEntry{
		"demo": {Versions: []string{"1.0", "1.1"}, ActiveVersion: "1.0"},
	}}
	m.OnUpgradeHosted = func(_ map[string]string, dryRun bool, _ func(BatchLine), done func(string)) {
		done("预览：1 家")
	}
	m.startBatchPreview(&m.upgradeFlow, true)
	if m.upgradeFlow.stage != batchConfirming {
		t.Fatalf("应进待确认态，实为 %d", m.upgradeFlow.stage)
	}
}
