package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"guixu/internal/spec"
	gx "guixu/internal/ui"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// wslTabDefs mirrors hanxi's focused WSL panes: each tab is one surface. The
// toolbar shows full names on desktop and short names when the strip is narrow
// (the 400px layout still fits all seven without clipping).
type wslTabDef struct {
	id, short, full string
}

var wslTabDefs = []wslTabDef{
	{"ready", "就绪", "就绪检测"},
	{"distros", "发行版", "本机发行版"},
	{"add", "添加", "添加实例"},
	{"versions", "版本", "本体版本"},
	{"ports", "端口", "端口转发"},
	{"usb", "USB", "USB 直通"},
	{"maintain", "维护", "配置维护"},
}

func newWslWorkspace(inv *app.Invalidator) func(ui.C) {
	return wslWorkspace(inv, new(wslStageMonitor))
}

func wslWorkspace(inv *app.Invalidator, stage *wslStageMonitor) func(ui.C) {
	instancesDirty := false
	views := make([]func(ui.C), len(wslTabDefs))
	makers := []func() func(ui.C){
		func() func(ui.C) { return newWslReadinessView(inv) },
		func() func(ui.C) { return newWslInstancesWithStage(inv, stage, &instancesDirty) },
		func() func(ui.C) { return newWslAddInstanceView(inv, func() { instancesDirty = true }) },
		func() func(ui.C) { return newWslReleasesView(inv) },
		func() func(ui.C) { return newWslPortsView(inv) },
		func() func(ui.C) { return newWslUSBView(inv) },
		func() func(ui.C) { return newWslMaintenanceView(inv) },
	}
	tabID := wslTabDefs[0]
	tabLabel := wslTabDefs[0].full
	return func(c ui.C) {
		shell := gx.PageShell{
			ID:      spec.FeatureWSL,
			Kind:    "本机子系统",
			Title:   "WSL 子系统",
			Summary: "管理本机 Linux 发行版、资源配置与设备连接。",
			Tab:     &tabLabel,
			Toolbar: func(c ui.C) {
				ui.Column(c.Key("wsl-toolbar")).FillWidth().Shrink(0).PadY(4).Children(func() {
					ui.Container(c.Key("wsl-tabs-box")).FillWidth().Children(func() {
						full := c.AtLeast(ui.Width(640))
						ui.Tabs(c.Key("wsl-tabs"), &tabID, wslTabDefs, func(t wslTabDef) string {
							if full {
								return t.full
							}
							return t.short
						}).FillWidth().MaxWidth(640).FontSize(12)
						for _, t := range wslTabDefs {
							if t == tabID {
								tabLabel = t.full
								break
							}
						}
					})
				})
			},
			Scroll: func(active string) string { return "WSL " + active },
		}
		shell.View(c, func(active string) {
			stage.banner(c.Key("wsl-task"))
			idx := 0
			for i, t := range wslTabDefs {
				if t.full == active {
					idx = i
					break
				}
			}
			if views[idx] == nil {
				views[idx] = makers[idx]()
			}
			views[idx](c.Key("wsl-view:" + wslTabDefs[idx].id))
		})
	}
}

// newWslMaintenanceView pairs the config editor with system maintenance on one
// focused maintenance tab (config/shutdown + optional features + uninstall).
func newWslMaintenanceView(inv *app.Invalidator) func(ui.C) {
	config, system := newWslConfigView(inv), newWslSystemView(inv)
	return func(c ui.C) {
		config(c)
		system(c)
	}
}

// wslFactsTimeout bounds one overview read: three short wsl.exe probes plus the
// host config file, all of them the same queries the tabs already run.
const wslFactsTimeout = 20 * time.Second

// wslFacts carries the overview band. Every field is a value the backend already
// reports; an item that could not be read stays zero and is simply not drawn.
type wslFacts struct {
	version      string
	distros      int
	registered   bool
	running      int
	runningKnown bool
	limits       string
}

// wslReadFacts gathers the band from existing reads only: the product version out
// of wsl.exe --version, the registry registrations, the running list the shutdown
// preview uses, and the current values the config page reports for its fields.
func wslReadFacts(ctx context.Context) (wslFacts, error) {
	var f wslFacts
	var problems []error
	if out, err := lifecycleRun(ctx, "wsl.exe", "--version"); err != nil {
		problems = append(problems, fmt.Errorf("本体版本：%w", err))
	} else if m := wslProductLine.FindStringSubmatch(out); m != nil {
		f.version = m[1]
	} else {
		problems = append(problems, errors.New("本体版本：未识别 WSL 产品版本"))
	}
	loc, err := lifecycleLocations()
	if err != nil {
		problems = append(problems, fmt.Errorf("发行版登记：%w", err))
	} else {
		f.registered = true
		f.distros = len(loc)
		running, err := wcfgRunning(ctx, lifecycleRun, func() (map[string]string, error) { return loc, nil })
		if err != nil {
			problems = append(problems, fmt.Errorf("运行实例：%w", err))
		} else {
			f.runningKnown = true
			f.running = len(running)
		}
	}
	doc, err := wcfgRead(ctx, "")
	if err != nil {
		problems = append(problems, fmt.Errorf("资源上限：%w", err))
	} else {
		f.limits = wslResourceLimits(doc)
	}
	return f, errors.Join(problems...)
}

// wslResourceLimits reuses the config page's own reading of the host file: asking
// wcfgUpdate for the value of a field without changing it. A key that is not set
// is left out instead of being replaced with a guessed default.
func wslResourceLimits(doc wcfgDoc) string {
	short := map[string]string{"memory": "内存", "processors": "处理器"}
	var parts []string
	for _, field := range wcfgHost {
		label, ok := short[field.key]
		if !ok {
			continue
		}
		old, _, err := wcfgUpdate(doc, field, "")
		if err != nil || strings.TrimSpace(old) == "" {
			continue
		}
		parts = append(parts, label+" "+strings.TrimSpace(old))
	}
	return strings.Join(parts, " · ")
}

// wslFactsBand is the status band under the header. It reports what it holds and
// what it could not read, and it never invents a number for a missing item.
func wslFactsBand(c ui.C, job *ipJob[wslFacts], reload func()) {
	managementSection(c, "本机现状", func() {
		wslFactsBody(c, job, reload)
	})
}

// wslFactsBody renders the compact hanxi-style status chips and refresh button;
// the readiness tab places it in its control panel instead of a separate card.
func wslFactsBody(c ui.C, job *ipJob[wslFacts], reload func()) {
	f := job.value
	busy := job.done != nil
	type chip struct {
		label string
		tone  gx.BadgeTone
	}
	chips := make([]chip, 0, 5)
	switch {
	case busy:
		chips = append(chips, chip{"正在读取本机现状…", gx.BadgeNeutral})
	case job.status == "":
		chips = append(chips, chip{"尚未读取", gx.BadgeNeutral})
	case job.status == "已完成":
		// facts below carry the state; no extra badge
	default:
		chips = append(chips, chip{"读取失败", gx.BadgeDanger})
	}
	if f.version != "" {
		chips = append(chips, chip{"WSL " + f.version, gx.BadgeAccent})
	}
	if f.registered {
		chips = append(chips, chip{fmt.Sprintf("发行版 %d", f.distros), gx.BadgeNeutral})
	}
	if f.runningKnown {
		chips = append(chips, chip{fmt.Sprintf("运行中 %d", f.running), gx.BadgeNeutral})
	}
	if f.limits != "" {
		chips = append(chips, chip{"资源上限 " + f.limits, gx.BadgeNeutral})
	}
	ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		ui.Flow(c.Key("chips")).Gap(6).Items(ui.Center).Grow(1).Children(func() {
			for _, item := range chips {
				gx.Badge(c, item.label, item.tone)
			}
		})
		if gx.Button(c.Key("reload"), "刷新现状", gx.ButtonToolbar).Outline().Disabled(busy).Clicked() {
			reload()
		}
	})
	if !busy && job.status == "已完成" && len(chips) == 0 {
		ui.Wrap(c, "没有读到 WSL 本体版本、发行版登记或资源上限。").Muted()
	}
	if !busy && job.status != "" && job.status != "已完成" {
		ui.Wrap(c, job.status).Color(c.Theme().Danger)
	}
}
