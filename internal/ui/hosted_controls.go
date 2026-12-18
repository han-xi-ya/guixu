package ui

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func (m *Model) SetVersionsPanel(fn func(ui.C, string)) { m.versionsPanel = fn }
func (m *Model) SetProcessPanel(fn func(ui.C, string))  { m.processPanel = fn }

// SetApplicationConsole replaces only the process controls for a service with its own lifecycle.
func (m *Model) SetApplicationConsole(id string, view func(ui.C)) {
	defaultPanel := m.processPanel
	m.processPanel = func(c ui.C, selected string) {
		if selected == id {
			view(c)
			return
		}
		if defaultPanel != nil {
			defaultPanel(c, selected)
		}
	}
}

// AddConsolePanel appends a software-specific control block to the generic console
// without replacing process controls (e.g. CrossDesk login-autostart + watchdog).
func (m *Model) AddConsolePanel(id string, view func(ui.C)) {
	if m.consoleExtras == nil {
		m.consoleExtras = map[string]func(ui.C){}
	}
	m.consoleExtras[id] = view
}

// RefreshHosted invalidates the old remote snapshot even if a fetch is in flight.
// Call on the UI thread after changing a local version.
func (m *Model) RefreshHosted(id string) {
	m.reloadLedger()
	delete(m.remote, id)
}

// managedVersions is the in-package spelling of the shell's versions tab.
const managedVersions = VersionsTab

func segment(c ui.C, label string, active, disabled bool) bool {
	b := button(c.Key(label), label, buttonToolbar)
	if active {
		b = b.Outline()
	} else {
		b = b.Ghost()
	}
	return b.Disabled(disabled).Clicked()
}

// panelCard is the untitled card body of a managed page; titled groups use
// SectionCard, so the padding, border and shadow exist once.
func panelCard(c ui.C) ui.Box {
	return ui.Column(c).FillWidth().Gap(space8).Pad(space12).Radius(radius8).Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS)
}

func (m *Model) hostedControls(c ui.C, id string) {
	s, registered := spec.Get(id)
	name, subtitle := id, "此软件有安装记录，但不在当前软件目录中。"
	if registered {
		name, subtitle = s.NameCN, s.Description
	}
	var dirs []HostedDataDir
	if m.hostedDataDirs != nil {
		dirs = m.hostedDataDirs(id)
	}
	tabs := ManagedTabs()
	if len(dirs) > 0 {
		tabs = append(append([]string{}, tabs...), hostedDataTab)
	} else if m.hostedTab == hostedDataTab {
		m.hostedTab = "" // 换到没有已声明数据目录的家：收起失效页签
	}
	shell := PageShell{
		ID:      id,
		Logo:    func(c ui.C) { Logo(c, id, 32) },
		Title:   name,
		Summary: subtitle,
		Tabs:    tabs,
		Tab:     &m.hostedTab,
		Loader: func() {
			if m.remoteLoader != nil && registered {
				m.remoteVersions(id, false)
			}
		},
		Scroll: func(tab string) string {
			switch tab {
			case managedVersions:
				return "滚动版本管理"
			case hostedDataTab:
				return "滚动数据目录"
			}
			return "滚动托管详情"
		},
	}
	e := m.own.Entries[id]
	shell.View(c, func(tab string) {
		switch tab {
		case managedVersions:
			m.hostedVersions(c, id, registered, e)
		case hostedDataTab:
			m.hostedDataDirTab(c, id, dirs)
		default:
			m.hostedConsole(c, id, registered, e, name, s)
		}
	})
}

// hostedVersions is the versions tab: the ledger's own records plus the upstream
// release list the shell's loader filled.
func (m *Model) hostedVersions(c ui.C, id string, registered bool, e *ledger.OwnEntry) {
	if m.versionsPanel == nil {
		if registered && m.importEntry != nil {
			m.importEntry(c.Key("import-entry"), id)
			m.importPanel(c.Key("import"), id)
		}
		m.receipts(c, id, e)
	} else {
		m.versionsPanel(c, id)
		if e != nil && (len(e.Versions) != 0 || len(m.driftFor(id)) != 0) {
			m.receiptFacts(c, id)
		}
	}
	if state := m.remote[id]; registered && state != nil {
		m.versionList(c.Key("versions-"+id), id, state)
	}
}

// receiptFacts 是版本卡下面剩下的账实事实：漂移（安装异常）逐条照报，
// 账实相符也明说。"注：生效 X：…"这类账本流水不再上屏 —— 卡片自己已经
// 标了"当前"与体量，流水不是新事实（红线 B5 的必须项一件没少）。
func (m *Model) receiptFacts(c ui.C, id string) {
	drift := m.driftFor(id)
	for _, d := range drift {
		ui.Text(c, "安装异常："+d).FontSize(c.Theme().Metrics.ScaledText(font13)).Color(c.Theme().Danger)
	}
	if len(drift) == 0 {
		ui.Text(c, "安装记录与本地文件一致。").Muted()
	}
}

// hostedConsole is the console tab: presence and lifecycle of what is installed,
// the software's own tools, and the collapsed about note.
func (m *Model) hostedConsole(c ui.C, id string, registered bool, e *ledger.OwnEntry, name string, s spec.Spec) {
	panelCard(c).Children(func() {
		ui.Flow(c).Gap(space8).Items(ui.Center).Children(func() {
			presenceChip(c, m.presenceLabel(id, registered))
			badge(c, statusOf(e), statusTone(statusOf(e)))
			ui.Text(c, "所选版本："+activeOf(e)).Muted()
		})
		if m.processPanel != nil && registered {
			ui.Divider(c)
			m.processPanel(c.Key("process"), id)
		} else {
			// 有进程面板时，实例信息就并排画在面板的实例行里；只有没面板才单独成行，避免两处重复。
			m.instanceStatusRows(c.Key("running-instances"), id)
		}
		if extra := m.consoleExtras[id]; extra != nil && registered {
			ui.Divider(c)
			extra(c)
		}
	})
	if m.shortcutPanel != nil && registered || m.actionRunner != nil && len(s.Actions) != 0 {
		SectionCard(c.Key("console-tools"), "快捷操作", func() {
			var shortcutNote string
			ui.Flow(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
				if m.shortcutPanel != nil && registered {
					shortcutNote = m.shortcutPanel(c.Key("shortcut"), id)
				}
				if m.actionRunner == nil {
					return
				}
				for i, a := range s.Actions {
					if button(c.KeyInt(i), a.Label, buttonToolbar).Outline().Clicked() {
						ok, result := m.actionRunner(id, a.Verb)
						prefix := "✓ "
						if !ok {
							prefix = "✗ "
						}
						m.actionResult = prefix + a.Label + "：" + result
					}
				}
			})
			if shortcutNote != "" {
				ui.Wrap(c, shortcutNote)
			}
			if m.actionResult != "" {
				ui.Wrap(c, m.actionResult)
				ui.Wrap(c, "发送命令不代表执行成功，请检查软件窗口。").Muted()
			}
		})
	}
	if registered {
		panelCard(c).Children(func() {
			if button(c.Key("about"), arrow(!m.aboutOpen)+" 关于 "+name, buttonToolbar).Ghost().Clicked() {
				m.aboutOpen = !m.aboutOpen
				m.aboutNote = ""
			}
			if m.aboutOpen {
				ui.Wrap(c, "托管程序："+s.Process.Exe)
				// 完整地址只在 GitHub 源画（非 Github 不编 URL）；拼接在数据层，界面只摆串。
				if s.Source.Kind == "Github" && s.Source.Owner != "" && s.Source.Name != "" {
					url := s.Source.RepositoryURL()
					ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
						ui.Text(c, "上游仓库："+url).Grow(1).Ellipsis()
						if button(c.Key("about-copy"), "复制", buttonInline).Outline().Clicked() {
							if err := app.SetClipboardText(url); err != nil {
								m.aboutNote = "复制失败：" + err.Error()
							} else {
								m.aboutNote = "已复制完整仓库地址"
							}
						}
						// 一键打开走装配层注入的同一个外链回调（与版本表的发布页同一机制）。
						if m.versionActions.OpenRelease != nil && button(c.Key("about-open"), "打开", buttonInline).Outline().Clicked() {
							if err := m.versionActions.OpenRelease(url); err != nil {
								m.aboutNote = "无法打开仓库：" + err.Error()
							} else {
								m.aboutNote = ""
							}
						}
					})
					if m.aboutNote != "" {
						ui.Wrap(c, m.aboutNote).Muted()
					}
				}
				if q := quirksText(s); q != "" {
					ui.Wrap(c, "运行特性："+q).Muted()
				}
			}
		})
	}
}
