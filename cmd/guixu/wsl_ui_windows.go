package main

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

// wslTone is the semantic color of a WSL callout, badge or feedback line.
type wslTone uint8

const (
	wslToneNeutral wslTone = iota
	wslToneAccent
	wslToneWarning
	wslToneDanger
)

func wslToneColor(c ui.C, tone wslTone) ui.Color {
	t := c.Theme()
	switch tone {
	case wslToneAccent:
		return t.Success
	case wslToneWarning:
		return t.WarningColor()
	case wslToneDanger:
		return t.Danger
	default:
		return t.MutedForeground
	}
}

// wslCallout draws a tinted, bordered container for confirmation, warning,
// error and success panels. The title/description stay with the caller.
func wslCallout(c ui.C, tone wslTone, body func(ui.C)) {
	t := c.Theme()
	fg := wslToneColor(c, tone)
	bg := fg.WithAlpha(0.08).Over(t.Card)
	border := fg.WithAlpha(0.25).Over(t.Card)
	if tone == wslToneNeutral {
		bg = t.Muted
		border = t.Border
	}
	ui.Column(c).FillWidth().Gap(6).Pad(10).Radius(8).Background(bg).Border(1, border).Children(func() {
		body(c)
	})
}

// wslSoftBox is the quiet container for raw command output and long paths.
func wslSoftBox(c ui.C, body func(ui.C)) {
	ui.Column(c).FillWidth().Gap(4).Pad(8).Radius(6).Background(c.Theme().Muted).Children(func() {
		body(c)
	})
}

// wslField is a visible label + input: viva's floating label stays hidden while
// the value is empty, so every WSL form carries its own label. A positive width
// gives the column a fixed width inside a Flow; zero fills the line.
func wslField(c ui.C, label string, value *string, placeholder string, width float32) {
	col := ui.Column(c).Gap(2)
	if width > 0 {
		col = col.Width(width)
	} else {
		col = col.FillWidth()
	}
	col.Children(func() {
		ui.Wrap(c, label).FontSize(12).Muted()
		ui.TextField(c, value, label, placeholder).FillWidth()
	})
}

// wslStatusBadge maps a job status string to a short chip. Empty status draws
// nothing; a failed status keeps the reason out of the chip and in the caller.
func wslStatusBadge(c ui.C, status string) bool {
	if status == "" {
		return false
	}
	label, tone := status, gx.BadgeNeutral
	switch {
	case status == "已完成":
		label, tone = status, gx.BadgeAccent
	case strings.HasPrefix(status, "失败"):
		label, tone = "失败", gx.BadgeDanger
	case strings.HasPrefix(status, "正在"):
		tone = gx.BadgeNeutral
	}
	gx.Badge(c, label, tone)
	return true
}

// wslFeedbackLine renders an operation message. Messages beginning with "已"
// are successful completions; failure markers turn red; everything else stays
// muted.
func wslFeedbackLine(c ui.C, msg string) {
	if msg == "" {
		return
	}
	switch {
	case strings.HasPrefix(msg, "已"):
		ui.Wrap(c, msg).Color(c.Theme().Success)
	case strings.Contains(msg, "失败") || strings.Contains(msg, "无法") || strings.Contains(msg, "不能") ||
		strings.Contains(msg, "损坏") || strings.Contains(msg, "拒绝") || strings.Contains(msg, "须") ||
		strings.Contains(msg, "请") || strings.Contains(msg, "未完成") || strings.Contains(msg, "不可用") ||
		strings.Contains(msg, "未检测到") || strings.Contains(msg, "错误") || strings.Contains(msg, "异常") ||
		strings.Contains(msg, "未找到"):
		ui.Wrap(c, msg).Color(c.Theme().Danger)
	default:
		ui.Wrap(c, msg).Muted()
	}
}

// wslResultBox renders a finished or failed job's output without claiming
// success for an empty read.
func wslResultBox(c ui.C, status, value string) {
	if status == "" && value == "" {
		return
	}
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		if status != "" && status != "已完成" {
			if strings.HasPrefix(status, "失败") {
				ui.Wrap(c, status).Color(c.Theme().Danger)
			} else {
				ui.Wrap(c, status).Muted()
			}
		}
		if value != "" {
			wslSoftBox(c.Key("value"), func(c ui.C) {
				ui.Wrap(c, value).FontSize(12)
			})
		}
	})
}

// wslSizeText formats a release asset size in MiB.
func wslSizeText(n int64) string {
	if n <= 0 {
		return "大小未知"
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}

// wslPlanDecision is what the shared 执行前确认 callout asked the caller to do.
type wslPlanDecision uint8

const (
	wslPlanNone wslPlanDecision = iota
	wslPlanCancel
	wslPlanExecute
)

// wslPlanConfirm draws the 执行前确认 callout shared by the distro console and
// the add-instance imports. The caller owns pending, execution and dirty marking.
func wslPlanConfirm(c ui.C, p instancePlan, phrase *string) wslPlanDecision {
	decision := wslPlanNone
	wslCallout(c.Key("confirm"), wslToneWarning, func(c ui.C) {
		ui.Text(c, p.op+"："+p.subject()).Bold()
		wslSoftBox(c.Key("details"), func(c ui.C) {
			if !p.importing() {
				ui.Wrap(c, "实例目录："+p.base).FontSize(12).Mono()
			}
			if p.needsDir() {
				ui.Wrap(c, "目标目录："+p.dir).FontSize(12).Mono()
			}
			if p.op == "克隆" {
				ui.Wrap(c, "克隆名："+p.newName).FontSize(12).Mono()
			}
			if p.needsFile() {
				ui.Wrap(c, "归档："+p.file).FontSize(12).Mono()
			}
		})
		switch p.op {
		case "打开终端", "打开文件夹":
			ui.Wrap(c, "访问所选发行版可能会启动它。").FontSize(12)
		case "重启", "终止":
			ui.Wrap(c, "此操作会中断所选发行版的全部进程，请先保存工作。其他发行版不会被终止。").FontSize(12)
		case "注销", "移动":
			ui.Wrap(c, "注销会在备份成功后永久删除实例；移动前请独立备份。取消不会回滚已完成的步骤。").FontSize(12)
		case "克隆", "压缩":
			ui.Wrap(c, "检查和备份阶段可取消；进入导入或原地压缩后不可取消。已生成的备份将保留。").FontSize(12)
		case "导入 tar", "导入 tar.gz", "导入 VHDX":
			ui.Wrap(c, "导入不会改动源归档；目标目录必须不存在，已有同名或重叠路径会被拒绝。大归档解包可能耗时数分钟。").FontSize(12)
		}
		want := p.op + " " + p.subject()
		wslField(c.Key("phrase"), "输入确认文字："+want, phrase, "", 0)
		ui.Flow(c.Key("actions")).FillWidth().Gap(6).Children(func() {
			if gx.Button(c.Key("back"), "取消预览", gx.ButtonToolbar).Outline().Clicked() {
				decision = wslPlanCancel
			} else {
				exec := gx.Button(c.Key("go"), "执行已预览的操作", gx.ButtonToolbar).Disabled(*phrase != want)
				switch p.op {
				case "注销", "移动", "压缩", "终止", "重启":
					exec = exec.DestructiveOutline()
				}
				if exec.Clicked() {
					decision = wslPlanExecute
				}
			}
		})
	})
	return decision
}
