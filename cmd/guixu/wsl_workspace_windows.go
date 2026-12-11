package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"guixu/internal/spec"
	gx "guixu/internal/ui"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// wslTabs collapses the seven flat tools into three reading groups. The first is
// where the page lands, and every group runs through the one scroll region the
// public shell owns.
var wslTabs = []string{"发行版", "WSL 本体", "集成"}

// wslPart is one original view hung inside a group. title keeps the pre-collapse
// label as the view's key so the widget keys each view builds for itself stay
// exactly where they were, and the view is still built only on first use.
type wslPart struct {
	title    string
	makeView func(*app.Invalidator) func(ui.C)
	view     func(ui.C)
}

// Keep each tool's state when switching tabs, and construct it only on first use.
func newWslWorkspace(inv *app.Invalidator) func(ui.C) {
	return wslWorkspace(inv, new(wslStageMonitor))
}

func wslWorkspace(inv *app.Invalidator, stage *wslStageMonitor) func(ui.C) {
	groups := [][]wslPart{
		// 发行版：实例清单、详情与启停计划的落点。
		{{"发行版实例", func(inv *app.Invalidator) func(ui.C) { return newWslInstancesWithStage(inv, stage) }, nil}},
		// WSL 本体：检查与安装（含安装官方发行版）、官方版本、全局资源配置。
		{{"控制台与安装", newWslLifecycleView, nil}, {"版本管理", newWslReleasesView, nil}, {"资源与配置", newWslConfigView, nil}},
		// 集成：端口转发、USB 直通与影响整机的系统维护。
		{{"端口转发", newWslPortsView, nil}, {"USB 设备", newWslUSBView, nil}, {"系统维护", newWslSystemView, nil}},
	}
	var band ipJob[wslFacts]
	bandStarted := false
	tab := ""
	return func(c ui.C) {
		shell := gx.PageShell{
			ID:      spec.FeatureWSL,
			Kind:    "本机子系统",
			Title:   "WSL 子系统",
			Summary: "管理本机 Linux 发行版、资源配置与设备连接。",
			Tabs:    wslTabs,
			Tab:     &tab,
			Scroll:  func(active string) string { return "WSL " + active },
		}
		shell.View(c, func(active string) {
			stage.banner(c.Key("wsl-task"))
			band.poll()
			if !bandStarted {
				bandStarted = true
				band.start(inv.Invalidate, wslFactsTimeout, wslReadFacts)
			}
			wslFactsBand(c.Key("wsl-overview"), &band, func() {
				band.start(inv.Invalidate, wslFactsTimeout, wslReadFacts)
			})
			group := groups[slices.Index(wslTabs, active)]
			for j := range group {
				p := &group[j]
				if p.view == nil {
					p.view = p.makeView(inv)
				}
				p.view(c.Key("wsl:" + p.title))
			}
		})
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
	f := job.value
	busy := job.done != nil
	managementSection(c, "本机现状", func() {
		ui.Flow(c).FillWidth().Gap(6).Children(func() {
			switch {
			case busy:
				ui.Badge(c, "正在读取本机现状…").Secondary()
			case job.status == "":
				ui.Badge(c, "尚未读取").Secondary()
			}
			if f.version != "" {
				ui.Badge(c, "WSL "+f.version).Secondary()
			}
			if f.registered {
				ui.Badge(c, fmt.Sprintf("发行版 %d", f.distros)).Secondary()
			}
			if f.runningKnown {
				ui.Badge(c, fmt.Sprintf("运行中 %d", f.running)).Secondary()
			}
			if f.limits != "" {
				ui.Badge(c, "资源上限 "+f.limits).Secondary()
			}
			if ui.Button(c.Key("reload"), "刷新现状").Disabled(busy).Clicked() {
				reload()
			}
		})
		if !busy && job.status != "" && job.status != "已完成" {
			ui.Wrap(c, job.status)
		}
	})
}
