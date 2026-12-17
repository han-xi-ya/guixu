package main

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/card"
	"guixu/internal/environment/detect"
	gx "guixu/internal/ui"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
)

type envCLI struct {
	name, display string
	pattern       *regexp.Regexp
}

func (d envCLI) Name() string          { return d.name }
func (d envCLI) Display() string       { return d.display }
func (d envCLI) VersionArgs() []string { return []string{"--version"} }
func (d envCLI) Parse(s string) string {
	if m := d.pattern.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}
func init() {
	detect.Register(envCLI{"claude", "Claude Code", regexp.MustCompile(`(?m)^([0-9]+\.[0-9]+\.[0-9]+(?:[-+][\w.-]+)?)\s+\(Claude Code\)`)})
	detect.Register(envCLI{"codex", "Codex CLI", regexp.MustCompile(`(?m)^codex-cli\s+([0-9]+\.[0-9]+\.[0-9]+(?:[-+][\w.-]+)?)`)})
}

// 仅展示手动升级办法；PATH 中的命令可能是管理器的 shim，不能据此认定安装来源。
func packageManagerAdvice(name string) (command, caution string) {
	switch name {
	case "npm":
		return "npm install --global npm@latest", "若 Node.js 由 nvm、fnm、Volta、Scoop 等管理，请用原管理器升级，避免覆盖命令入口或写入错误的全局目录。"
	case "pnpm":
		return "pnpm self-update", "若 pnpm 由 Corepack、Volta、Scoop 等提供，请用原管理器升级；self-update 不适用于所有来源。"
	default:
		return "", ""
	}
}

// envGroupOther 是未列出工具自动落入的组名。
const envGroupOther = "其他"

// envGroup 是界面上一个分组：items 是当前筛选下要渲染的卡片，计数覆盖组内全部工具。
type envGroup struct {
	title            string
	items            []detect.ToolInfo
	installed, total int
}

// envArrange 按 detect.EnvGroups 的顺序排布结果，并按筛选决定每组要渲染哪些卡片。
func envArrange(rows []detect.ToolInfo, keep func(detect.ToolInfo) bool) []envGroup {
	byName := make(map[string]detect.ToolInfo, len(rows))
	for _, r := range rows {
		byName[r.Name] = r
	}
	grouped := make(map[string]bool, len(rows))
	out := make([]envGroup, 0, len(detect.EnvGroups)+1)
	for _, g := range detect.EnvGroups {
		grp := envGroup{title: g.Title}
		for _, name := range g.Names {
			r, ok := byName[name]
			if !ok {
				continue
			}
			grouped[name] = true
			grp.total++
			if r.Status == detect.StatusInstalled {
				grp.installed++
			}
			if keep(r) {
				grp.items = append(grp.items, r)
			}
		}
		if grp.total > 0 {
			out = append(out, grp)
		}
	}
	rest := envGroup{title: envGroupOther}
	for _, r := range rows {
		if grouped[r.Name] {
			continue
		}
		rest.total++
		if r.Status == detect.StatusInstalled {
			rest.installed++
		}
		if keep(r) {
			rest.items = append(rest.items, r)
		}
	}
	if rest.total > 0 {
		out = append(out, rest)
	}
	return out
}

// envTone 是徽标与提示文字的语义配色，界面各处不再自己挑颜色。
type envTone uint8

const (
	envToneMuted envTone = iota
	envToneOK
	envToneWarn
	envToneDanger
)

func (t envTone) color(theme *gfx.Theme) gfx.Color {
	switch t {
	case envToneOK:
		return theme.Success
	case envToneWarn:
		return theme.WarningColor()
	case envToneDanger:
		return theme.Danger
	default:
		return theme.MutedForeground
	}
}

// envStatusText 给出卡片徽标上的状态词；某工具在途时优先显示「检测中」。
func envStatusText(status detect.Status, pending bool) (string, envTone) {
	if pending {
		return "检测中…", envToneMuted
	}
	switch status {
	case detect.StatusInstalled:
		return "已安装", envToneOK
	case detect.StatusStoreStub:
		return "商店存根", envToneWarn
	case detect.StatusError:
		return "检测失败", envToneDanger
	case detect.StatusMissing:
		return "未安装", envToneMuted
	default:
		return "未知", envToneMuted
	}
}

// envFilterKind 是顶部总览里的状态档位。
type envFilterKind uint8

const (
	envFilterAll envFilterKind = iota
	envFilterInstalled
	envFilterMissing
	envFilterProblem
)

var envFilterKinds = []envFilterKind{envFilterAll, envFilterInstalled, envFilterMissing, envFilterProblem}

func (f envFilterKind) label(count int) string {
	return fmt.Sprintf("%s %d", []string{"全部", "已安装", "未安装", "异常"}[f], count)
}

// shows 判定一条结果在当前档位下是否可见；「异常」含检测失败与商店存根。
func (f envFilterKind) shows(r detect.ToolInfo) bool {
	switch f {
	case envFilterInstalled:
		return r.Status == detect.StatusInstalled
	case envFilterMissing:
		return r.Status == detect.StatusMissing
	case envFilterProblem:
		return r.Status == detect.StatusError || r.Status == detect.StatusStoreStub
	default:
		return true
	}
}

// envVersionKey 粗归一版本号（去 v / go 前缀、去 .windows.N 与预发布尾巴），
// 只为「官方最新是否等于本地」给个粗略口径，不参与任何安装决策。
func envVersionKey(v string) string {
	s := strings.ToLower(strings.TrimSpace(v))
	s = strings.TrimPrefix(s, "go")
	s = strings.TrimPrefix(s, "v")
	if i := strings.Index(s, ".windows."); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexAny(s, "-+"); i > 0 {
		s = s[:i]
	}
	return s
}

// envReleaseVerdict 只在本地与官方都能归出版本时才下结论，避免拿两种格式硬比。
func envReleaseVerdict(local, release string) (string, envTone) {
	a, b := envVersionKey(local), envVersionKey(release)
	if a == "" || b == "" {
		return "", envToneMuted
	}
	if a == b {
		return "已是官方最新", envToneOK
	}
	return "与本地版本不同", envToneWarn
}

type environmentLinks struct {
	directory, website func(string) error
	inTerminal         func(id, name string)
}

func newEnvironmentView(inv *app.Invalidator, navigate func()) func(ui.C) {
	links := environmentLinks{directory: procexec.OpenDirectory, website: app.OpenURL}
	return environmentView(inv, detect.RunAll, detect.RunOne, links, queryEnvironmentRelease, navigate)
}

func environmentView(inv *app.Invalidator, all func(context.Context) []detect.ToolInfo, one func(context.Context, string) (detect.ToolInfo, error), links environmentLinks, query func(string) (string, error), navigate func()) func(ui.C) {
	var rows []detect.ToolInfo
	type reply struct {
		rows   []detect.ToolInfo
		single bool
		name   string
		err    error
	}
	done := make(chan reply, 1)
	releases := make(map[string]envReleaseResult)
	// 缓冲放宽到一轮自动查询的全部来源，后台结果不会堵在发送上。
	releaseDone := make(chan envReleaseResult, len(environmentReleases))
	inflightRelease := make(map[string]bool)
	autoReleased := false
	started, busy := false, false
	allPending := false
	pending := make(map[string]bool)
	message := ""
	bad := false
	filter := envFilterAll
	refresh := func(name string) {
		busy = true
		message = "正在检测本机工具…"
		bad = false
		if name == "" {
			allPending = true
		} else {
			pending[name] = true
		}
		go func() {
			ctx := context.Background()
			if name == "" {
				done <- reply{rows: all(ctx)}
			} else {
				r, e := one(ctx, name)
				done <- reply{[]detect.ToolInfo{r}, true, name, e}
			}
			inv.Invalidate()
		}()
	}
	// lookup 发起一次官方版本查询；同名在途直接跳过，自动批量与手动重试共用这一份幂等口径。
	// 查询不再占用 busy（那是本机检测的闸门），否则一轮自动查询会把重新检测按钮按住好几秒。
	lookup := func(name, display string) {
		if query == nil || inflightRelease[name] {
			return
		}
		inflightRelease[name] = true
		message = "正在查询 " + display + " 官方版本…"
		bad = false
		go func() {
			v, err := query(name)
			releaseDone <- envReleaseResult{name, v, time.Now(), err}
			inv.Invalidate()
		}()
	}
	// autoLookup 在本机检测完成后自动拉起一轮官方版本查询，每个页面实例只发一次：
	// 切走再回（闭包状态还在）不重发，重查只走各卡片上的手动按钮。
	autoLookup := func() {
		if autoReleased || query == nil {
			return
		}
		autoReleased = true
		n := 0
		for _, r := range rows {
			if _, ok := environmentReleases[r.Name]; !ok {
				continue
			}
			if _, cached := releases[r.Name]; cached {
				continue
			}
			lookup(r.Name, r.Display)
			n++
		}
		if n > 0 {
			message = fmt.Sprintf("正在自动查询官方版本，共 %d 项…", n)
		}
	}
	action := func(e error, ok string) {
		if e != nil {
			message, bad = e.Error(), true
		} else {
			message, bad = ok, false
		}
	}
	openLink, receiveLink := environmentLinkWorker(inv)
	detecting := func(name string) bool { return allPending || pending[name] }
	return func(c ui.C) {
		if !started {
			started = true
			refresh("")
		}
		select {
		case result := <-done:
			busy, allPending = false, false
			if result.err != nil {
				delete(pending, result.name)
				message, bad = result.err.Error(), true
			} else if !result.single {
				rows = slices.DeleteFunc(result.rows, func(r detect.ToolInfo) bool { return standaloneTool(r.Name) })
				message, bad = fmt.Sprintf("检测完成，共 %d 项", len(rows)), false
				autoLookup()
			} else {
				r := result.rows[0]
				delete(pending, r.Name)
				for i := range rows {
					if rows[i].Name == r.Name {
						rows[i] = r
						break
					}
				}
				message, bad = r.Display+" 检测完成", false
			}
		case result := <-releaseDone:
			delete(inflightRelease, result.name)
			releases[result.name] = result
			switch {
			case len(inflightRelease) > 0:
				message = fmt.Sprintf("正在查询官方版本，剩余 %d 项…", len(inflightRelease))
				bad = false
			case allPending || len(pending) > 0:
				// 本机检测仍在途，它的提示优先，不动。
			default:
				message, bad = "", false
			}
		default:
		}
		if opened, ok := receiveLink(); ok {
			action(opened.err, opened.ok)
		}
		theme := c.Theme()
		small := theme.Metrics.FontSizeS
		counts := map[detect.Status]int{}
		for _, r := range rows {
			counts[r.Status]++
		}
		installed := counts[detect.StatusInstalled]
		groups := envArrange(rows, func(r detect.ToolInfo) bool { return filter.shows(r) })
		shown := 0
		for _, g := range groups {
			shown += len(g.items)
		}
		toolCard := func(r detect.ToolInfo) {
			k := c.Key(r.Name)
			inFlight := detecting(r.Name)
			label, tone := envStatusText(r.Status, inFlight)
			field := func(name string, body func()) {
				ui.Row(k.Key("field:" + name)).FillWidth().Gap(6).Items(ui.Start).Children(func() {
					ui.Text(k, name).Muted().FontSize(small).Width(52)
					ui.Column(k).Grow(1).Basis(0).Children(body)
				})
			}
			card.View(k, card.Spec{
				Size:  card.Small,
				Title: r.Display,
				Extra: func() {
					ui.Badge(k, label).Secondary().Color(tone.color(theme))
				},
				FooterBorder: true,
				Footer: func() {
					ui.Flow(k).Gap(4).Children(func() {
						if ui.Button(k.Key("one"), "重新检测").Ghost().Small().Disabled(busy).Clicked() {
							refresh(r.Name)
						}
						if r.Path != "" && ui.Button(k.Key("copy-path"), "复制路径").Ghost().Small().Clicked() {
							action(ui.SetClipboardText(r.Path), "路径已复制")
						}
						if _, ok := environmentReleases[r.Name]; ok && ui.Button(k.Key("release"), "重新查询官方版本").Ghost().Small().Disabled(busy || inflightRelease[r.Name]).Clicked() {
							lookup(r.Name, r.Display)
						}
					})
				},
			}, func() {
				field("版本", func() {
					switch {
					case inFlight && r.Version != "":
						ui.Wrap(k, "上次："+r.Version).Muted()
					case r.Version != "":
						ui.Text(k, r.Version).Mono()
					default:
						ui.Wrap(k, "未检测到版本").Muted()
					}
				})
				field("路径", func() {
					if r.Path == "" {
						ui.Wrap(k, "PATH 中未找到命令").Muted()
						return
					}
					link := ui.Wrap(k, r.Path).Mono().Color(theme.Primary).
						Hit(ui.ID(k.Key("open-path")), r.Path).Tooltip("点击打开所在目录")
					if link.Clicked() {
						openLink(links.directory, filepath.Dir(r.Path), "已打开安装目录")
					}
				})
				if site := detect.EnvSites[r.Name]; site != "" {
					field("下载", func() {
						link := ui.Wrap(k, site).Mono().Color(theme.Primary).
							Hit(ui.ID(k.Key("open-site")), site).Tooltip("点击打开官方下载页")
						if link.Clicked() {
							openLink(links.website, site, "已打开官方网站")
						}
					})
				}
				if r.Hint != "" {
					field("说明", func() {
						hint := ui.Wrap(k, r.Hint)
						switch r.Status {
						case detect.StatusError:
							hint.Color(theme.Danger)
						case detect.StatusStoreStub:
							hint.Color(theme.WarningColor())
						default:
							hint.Muted()
						}
					})
				}
				if source, ok := environmentReleases[r.Name]; ok {
					field("官方", func() {
						result, found := releases[r.Name]
						if !found {
							if inflightRelease[r.Name] {
								ui.Wrap(k, "正在自动查询官方版本…").Muted()
							} else {
								ui.Wrap(k, "尚未查询").Muted()
							}
							return
						}
						if result.err != nil {
							ui.Wrap(k, "官方版本查询失败："+result.err.Error()).Color(theme.Danger)
							ui.Wrap(k, "来源："+source.label).Muted()
							return
						}
						ui.Row(k).Gap(6).Items(ui.Start).Children(func() {
							ui.Text(k, result.version).Mono()
							if note, verdict := envReleaseVerdict(r.Version, result.version); note != "" {
								ui.Text(k, note).FontSize(small).Color(verdict.color(theme))
							}
						})
						ui.Wrap(k, "来源："+source.label).Muted()
						ui.Wrap(k, "查询时间："+result.checked.Format(time.RFC3339)).Muted()
					})
				}
				if d := r.Details; d != nil {
					if j := d.Java; j != nil {
						field("发行", func() { ui.Wrap(k, strings.Join([]string{j.Vendor, j.Runtime, j.VM}, " · ")) })
					}
					if dn := d.DotNet; dn != nil {
						for _, g := range []struct {
							name     string
							versions []string
						}{{"SDK", dn.SDKs}, {"运行时", dn.Runtimes}, {"桌面", dn.Desktops}, {"ASP.NET", dn.AspNetCore}} {
							if len(g.versions) > 0 {
								field(g.name, func() { ui.Wrap(k, strings.Join(g.versions, "、")).Mono() })
							}
						}
					}
				}
				if command, caution := packageManagerAdvice(r.Name); command != "" {
					advice := ui.State[bool](k, "advice")
					title := "手动升级参考"
					if *advice {
						title = "收起升级参考"
					}
					if ui.Button(k.Key("advice"), title).Ghost().Small().Clicked() {
						*advice = !*advice
					}
					if *advice {
						if r.Status != detect.StatusInstalled {
							ui.Wrap(k, "尚未确认此工具可用；以下命令仅供安装后参考。").Muted()
						}
						ui.Wrap(k, caution)
						ui.Wrap(k, command).Mono()
						ui.Wrap(k, "命令会修改全局环境。请先确认安装来源、路径与权限；归墟不执行，也不提权。").Muted()
						if ui.Button(k.Key("copy-upgrade"), "复制升级命令").Ghost().Small().Clicked() {
							action(ui.SetClipboardText(command), "升级命令已复制")
						}
					}
				}
			}).FillWidth()
		}
		shell := gx.PageShell{
			ID:      spec.FeatureEnvCheck,
			Kind:    "开发工具",
			Title:   "开发环境检测",
			Summary: "检测开发工具的安装路径与版本；不改动本机环境。",
			Scroll:  func(string) string { return "滚动工具清单" },
		}
		shell.View(c, func(string) {
			if navigate != nil && ui.Button(c.Key("ai-cli-entry"), "前往 AI 命令行").Outline().Clicked() {
				navigate()
			}
			card.View(c.Key("overview"), card.Spec{Size: card.Small}, func() {
				ui.Row(c).FillWidth().Gap(8).Items(ui.Start).Children(func() {
					ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
						if len(rows) == 0 {
							ui.Wrap(c, "正在检测本机开发工具…").Muted()
							ui.Progress(c, 0).Indeterminate()
						} else {
							ui.Text(c, fmt.Sprintf("本机已安装 %d / %d 项", installed, len(rows))).Bold()
							ui.Tabs(c.Key("filter"), &filter, envFilterKinds, func(f envFilterKind) string {
								if f == envFilterAll {
									return f.label(len(rows))
								}
								n := 0
								for _, r := range rows {
									if f.shows(r) {
										n++
									}
								}
								return f.label(n)
							}).Line().MaxWidth(460)
						}
						if message != "" {
							line := ui.Wrap(c, message)
							if bad {
								line.Color(theme.Danger)
							} else {
								line.Muted()
							}
						}
					})
					ui.Column(c).Gap(6).Children(func() {
						label := "重新检测全部"
						if busy {
							label = "检测中…"
						}
						if ui.Button(c.Key("all"), label).Disabled(busy).Clicked() {
							refresh("")
						}
						if ui.Button(c.Key("report"), "复制报告").Outline().Disabled(len(rows) == 0).Clicked() {
							var b strings.Builder
							for _, r := range rows {
								status, _ := envStatusText(r.Status, false)
								fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", r.Display, status, r.Version, r.Path, r.Hint)
							}
							action(ui.SetClipboardText(b.String()), "报告已复制")
						}
					})
				})
			}).FillWidth()
			if len(rows) > 0 && shown == 0 {
				ui.Wrap(c, "当前筛选没有工具，换一个状态档位看看。").Muted()
			}
			for _, g := range groups {
				if len(g.items) == 0 {
					continue
				}
				tone := envToneWarn
				switch {
				case g.installed == g.total:
					tone = envToneOK
				case g.installed == 0:
					tone = envToneMuted
				}
				ui.Row(c.Key("group:" + g.title)).FillWidth().Gap(6).Items(ui.Start).Children(func() {
					ui.Text(c, g.title).Bold().FontSize(theme.Metrics.ScaledText(16))
					ui.Badge(c, fmt.Sprintf("%d / %d", g.installed, g.total)).Secondary().Color(tone.color(theme))
				})
				ui.Grid(c.Key("grid:"+g.title), 320).FillWidth().Gap(8).Children(func() {
					for _, r := range g.items {
						toolCard(r)
					}
				})
			}
		})
	}
}
