package ui

import (
	"sort"

	vivaui "github.com/vivaui/viva/ui"
)

// 批量操作（一键升级 / 清理旧版）的屏面状态机：**预览 → 确认 → 逐条结果**。
// 破坏性动作默认先预览，确认闸才动手（红线 A3）；回调没接线的批量位整件不画（红线 A3）。
// 逐条文句由装配层从引擎成品句传来；调性（Tone）由装配层从引擎状态映射——
// 屏面只按档取色，不解析文本、不认识引擎类型。

const (
	batchIdle       = iota // 没开始
	batchWorking           // 预览/执行中（回调还在逐条送达）
	batchConfirming        // 预览完毕，等机主确认
	batchDone              // 整批收尾，结果挂着可回看
)

// BatchLine 是批量面板的一行：文本 + 封闭调性词表（ok/fail/plan/skip/info）。
type BatchLine struct {
	Text string
	Tone string
}

type batchFlow struct {
	stage   int
	lines   []BatchLine
	summary string
	targets map[string]string // 预览定下的目标集，确认执行沿用同一份
	ids     []string
}

func (f *batchFlow) busy() bool { return f.stage == batchWorking }

// hostedTargets 把账本翻成批量目标集（id → 生效版本），与"检测更新"同一口径。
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

// updatableTargets 从刚跑完的检测结果里挑"可升级"的家（生效版仍与检测时一致的才算，
// 中途版本变了的不进目标集——拿旧事实开新动作是编故事）。
func (m *Model) updatableTargets() map[string]string {
	out := make(map[string]string)
	for id, chk := range m.updateChecks {
		if chk.kind != "available" {
			continue
		}
		if e := m.own.Entries[id]; e == nil || len(e.Versions) == 0 || e.ActiveVersion != chk.version {
			continue
		}
		out[id] = chk.version
	}
	return out
}

// batchAction 是工具条按钮的统一入口：该流已有现场（进行中/待确认/有结果）就只把
// 面板切回去看，绝不悄悄重跑；空闲才起一轮新预览。
func (m *Model) batchAction(upgrade bool) {
	f := &m.upgradeFlow
	panel := "upgrade"
	if !upgrade {
		f, panel = &m.pruneFlow, "prune"
	}
	if m.own == nil {
		return
	}
	m.batchPanel = panel
	if f.stage != batchIdle {
		return
	}
	m.startBatchPreview(f, upgrade)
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

// startUpgradePreviewFor 从指定目标集起升级预览（"升级这 n 家"走这里，不重查全体）。
func (m *Model) startUpgradePreviewFor(targets map[string]string) {
	if m.own == nil || m.upgradeFlow.busy() || len(targets) == 0 {
		return
	}
	ids := make([]string, 0, len(targets))
	for id := range targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	m.batchPanel = "upgrade"
	m.upgradeFlow = batchFlow{stage: batchWorking, targets: targets, ids: ids}
	m.runBatch(&m.upgradeFlow, true, true)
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
	post := func(line BatchLine) { f.lines = append(f.lines, line) }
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

// batchSection 画批量面板：状态头（标题+进度章+收起）→ 限高可滚的逐条区（按调性上色）
// → 加粗汇总 → 钉在底部的确认闸。逐条再多也顶不翻软件列表，确认钮永远可见。
func (m *Model) batchSection(c vivaui.C, title, confirmLabel string, destructive bool,
	f *batchFlow, start, execute func()) {
	if f.stage == batchIdle {
		return
	}
	t := c.Theme()
	vivaui.Column(c.Key("batch-"+title)).FillWidth().Gap(space4).Pad(space8).Radius(radius8).
		Background(t.Card).Border(1, t.Border).Children(func() {
		vivaui.Row(c.Key("batch-head-" + title)).FillWidth().Gap(space8).Items(vivaui.Center).Children(func() {
			vivaui.Text(c, title).Bold()
			switch f.stage {
			case batchWorking:
				Badge(c, "进行中", BadgeAccent)
			case batchConfirming:
				Badge(c, "待确认", BadgeWarning)
			case batchDone:
				Badge(c, "已完成", BadgeNeutral)
			}
			vivaui.Spacer(c).Grow(1)
			if button(c.Key("batch-close-"+title), "收起", buttonInline).Ghost().Clicked() {
				*f = batchFlow{}
				m.batchPanel = ""
			}
		})
		if len(f.lines) > 0 {
			vivaui.Scroll(c.Key("batch-lines-" + title)).FillWidth().MaxHeight(240).Children(func() {
				vivaui.Column(c).FillWidth().Gap(2).Children(func() {
					for i, ln := range f.lines {
						line := vivaui.Wrap(c.KeyInt(i), ln.Text)
						switch ln.Tone {
						case "ok":
							line.Color(t.Success)
						case "fail":
							line.Color(t.Danger)
						case "plan":
							line.Color(t.WarningColor())
						case "skip":
							line.Muted()
						}
					}
				})
			})
		}
		if f.summary != "" {
			vivaui.Wrap(c, f.summary).Bold()
		}
		switch f.stage {
		case batchConfirming:
			vivaui.Row(c.Key("batch-gate-" + title)).Gap(space8).Children(func() {
				b := button(c.Key("batch-go-"+title), confirmLabel, buttonToolbar)
				if destructive {
					b = b.DestructiveOutline()
				} else {
					b = b.Outline()
				}
				if b.Clicked() {
					execute()
				}
				if button(c.Key("batch-cancel-"+title), "取消", buttonToolbar).Ghost().Clicked() {
					*f = batchFlow{}
					m.batchPanel = ""
				}
			})
		case batchDone:
			if button(c.Key("batch-again-"+title), "重新预览", buttonInline).Ghost().Clicked() {
				start()
			}
		}
	})
}
