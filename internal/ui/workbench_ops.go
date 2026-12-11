package ui

import (
	"sort"

	"github.com/vivaui/viva/ui"
)

// 批量操作（一键升级 / 清理旧版）的屏面状态机：**预览 → 确认 → 逐条结果**。
// 破坏性动作默认先预览，确认闸才动手（红线 A3）；回调没接线的批量位整件不画（红线 A3）。
// 这里的文本全部由装配层从引擎成品句传来，屏面不自己算数、不认识引擎类型。

const (
	batchIdle       = iota // 没开始
	batchWorking           // 预览/执行中（回调还在逐条送达）
	batchConfirming        // 预览完毕，等机主确认
	batchDone              // 整批收尾，结果挂着可回看
)

type batchFlow struct {
	stage   int
	lines   []string
	summary string
	targets map[string]string // 预览定下的目标集，确认执行沿用同一份
	ids     []string
}

func (f *batchFlow) busy() bool { return f.stage == batchWorking }

// hostedTargets 把账本翻成批量目标集（id → 生效版本），与"一键检测更新"同一口径。
func (m *Model) hostedTargets() (map[string]string, []string) {
	targets := make(map[string]string, m.hostedCount)
	var ids []string
	for id, e := range m.own.Entries {
		if e != nil && len(e.Versions) != 0 {
			targets[id] = e.ActiveVersion
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return targets, ids
}

// startBatchPreview 起一轮只读预览（upgrade=true 走升级，false 走清理）。
func (m *Model) startBatchPreview(f *batchFlow, upgrade bool) {
	if m.own == nil || f.busy() {
		return
	}
	targets, ids := m.hostedTargets()
	if len(targets) == 0 {
		*f = batchFlow{stage: batchDone, summary: "没有已托管的软件可操作。"}
		return
	}
	*f = batchFlow{stage: batchWorking, targets: targets, ids: ids}
	m.runBatch(f, upgrade, true)
}

// runBatchConfirmed 是确认闸后的真执行：目标集沿用预览那份，中途换账不作数。
func (m *Model) runBatchConfirmed(f *batchFlow, upgrade bool) {
	if f.busy() {
		return
	}
	*f = batchFlow{stage: batchWorking, targets: f.targets, ids: f.ids}
	m.runBatch(f, upgrade, false)
}

func (m *Model) runBatch(f *batchFlow, upgrade, dryRun bool) {
	post := func(message string) { f.lines = append(f.lines, message) }
	done := func(summary string) {
		f.summary = summary
		if dryRun {
			// 预览跑完 → 进"待确认"，画「确认执行」闸；不是直接进结果态。
			f.stage = batchConfirming
			return
		}
		// 真执行跑完 → 结果态；落位/认定变了，家底重读，屏面不拿旧账装新事。
		f.stage = batchDone
		m.reloadLedger()
	}
	if upgrade {
		m.OnUpgradeHosted(f.targets, dryRun, post, done)
	} else {
		m.OnPruneHosted(f.ids, dryRun, post, done)
	}
}

// batchSection 画一条批量操作流：进行中标进度，待确认时给确认闸，收尾后留逐条结果。
func (m *Model) batchSection(c ui.C, title, confirmLabel string, destructive bool,
	f *batchFlow, start, execute func()) {
	if f.stage == batchIdle {
		return
	}
	ui.Column(c.Key("batch-"+title)).FillWidth().Gap(space4).Pad(space8).
		Background(c.Theme().Card).Border(1, c.Theme().Border).Children(func() {
		label := title
		switch f.stage {
		case batchWorking:
			label += "中…"
		case batchConfirming:
			label += "预览"
		case batchDone:
			label += "结果"
		}
		ui.Text(c, label).Bold()
		for _, line := range f.lines {
			ui.Wrap(c, line)
		}
		if f.summary != "" {
			ui.Wrap(c, f.summary).Muted()
		}
		switch f.stage {
		case batchConfirming:
			ui.Row(c).Gap(space8).Children(func() {
				if button(c.Key("batch-cancel-"+title), "取消", buttonInline).Clicked() {
					*f = batchFlow{}
				}
				b := button(c.Key("batch-go-"+title), confirmLabel, buttonInline)
				if destructive {
					b = b.DestructiveOutline()
				} else {
					b = b.Outline()
				}
				if b.Clicked() {
					execute()
				}
			})
		case batchDone:
			if button(c.Key("batch-again-"+title), "重新预览", buttonInline).Ghost().Clicked() {
				start()
			}
		}
	})
}
