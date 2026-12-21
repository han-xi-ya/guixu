package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	gxui "guixu/internal/ui"
)

// frpcPage 是 frpc 穿透控制台（hanxi 口径）：项目列表 + 结构化编辑器 +
// 多实例运行 + 日志抽屉；版本托管标签走统一远程版本表。
// The owner cancels life on shutdown (not on navigation).
func frpcPage(life context.Context, inv *vivaapp.Invalidator, root string) func(ui.C) {
	store := newFrpcStore(root)
	migrateErr := frpcMigrateLegacy(root)
	art := artifact.New()
	art.CacheFile = dataroot.ReleasesCacheFileIn(root) // 清单落盘缓存：重启不冷拉，限流止血
	fetch := func(ctx context.Context, a artifact.Asset, want, dst string, report func(int64, int64)) error {
		_, err := art.FetchContext(ctx, a, want, dst, report)
		return err
	}
	db := openFrpcProjects(filepath.Join(root, "data", spec.AppFrpc, "projects.json"))
	mgr := newFrpcManager(inv.Invalidate)
	var versions []string
	var tag, selected, msg string
	if migrateErr != nil {
		msg = "迁移旧 frpc 目录失败：" + migrateErr.Error()
	}
	path := frpcDefaultConfig(root) // 导入与模板的默认位置：归墟自己的数据目录
	var tab string                  // 右上角标签：空为控制台，否则为版本管理。
	var op ipJob[string]
	var list ipJob[[]frpcRelease]
	var progress *gxui.DownloadProgress
	var releasesAt time.Time
	var downloadVer, downloadFail string // 列表行下载档（归一版本号认行）
	var manualDownload bool
	var manualNote, openNote string
	editing := -1 // -1 无；0 新建；>0 编辑第 editing-1 个项目
	var draft frpcProjectDraft
	var drawerID, confirmDel, importPath string
	first := true
	refresh := func() {
		var err error
		versions, err = store.versions()
		if err != nil {
			msg = "读取本地版本失败"
		}
		if err := db.reload(); err != nil {
			db.loadErr = err
		}
	}
	loadList := func() {
		list.start(inv.Invalidate, time.Minute, func(context.Context) ([]frpcRelease, error) {
			rs, stale, err := art.Releases("fatedier", "frp")
			if err != nil {
				return nil, err
			}
			if stale {
				return nil, errors.New("官方发布源不可达，请稍后重试")
			}
			rows := frpcUpstream(rs)
			releasesAt = time.Now()
			return rows, nil
		})
	}
	startDownload := func(version string) {
		for _, rel := range list.value {
			if strings.TrimPrefix(rel.tag, "v") != version {
				continue
			}
			current := new(gxui.DownloadProgress)
			progress, downloadVer, downloadFail = current, version, ""
			op.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) {
				return "", store.installAsset(ctx, rel.tag, rel.asset, rel.digest, fetch, func(n, t int64) {
					if current.Report(n, t) {
						inv.Invalidate()
					}
				})
			})
			return
		}
	}
	// startProject 校验后立即拉起该项目的实例（配置由项目生成，落 gen/ 下）。
	startProject := func(p frpcProject) {
		if p.Version == "" {
			msg = "先给项目绑定 frpc 版本（编辑里选）"
			return
		}
		exe := filepath.Join(store.root, p.Version, "frpc.exe")
		if fi, err := os.Stat(exe); err != nil || !fi.Mode().IsRegular() {
			msg = "版本 " + p.Version + " 不在本地，先去版本管理下载"
			return
		}
		body, err := frpcGenerateTOML(&p)
		if err != nil {
			msg = "生成配置失败：" + err.Error()
			return
		}
		cfg := filepath.Join(root, "data", spec.AppFrpc, "gen", p.ID+".toml")
		if err = os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
			msg = "建配置目录失败：" + err.Error()
			return
		}
		if err = os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			msg = "写配置文件失败：" + err.Error()
			return
		}
		msg = ""
		op.start(inv.Invalidate, 30*time.Second, func(ctx context.Context) (string, error) {
			return frpcLaunch(ctx, mgr, p.ID, exe, cfg, p.Name, p.Server.Token)
		})
	}
	saveDraft := func() {
		p, err := draft.toProject()
		if err != nil {
			msg = "项目不完整：" + err.Error()
			return
		}
		now := time.Now().Format("2006-01-02 15:04:05")
		p.UpdatedAt = now
		if editing == 0 {
			p.ID, p.CreatedAt = newFrpcID(), now
			db.projects = append(db.projects, p)
		} else {
			i := editing - 1
			p.ID, p.CreatedAt = db.projects[i].ID, db.projects[i].CreatedAt
			db.projects[i] = p
		}
		if err := db.save(); err != nil {
			msg = "保存失败：" + err.Error()
			return
		}
		editing, msg = -1, "项目已保存。"
	}
	return func(c ui.C) {
		if first {
			first = false
			refresh() // 首帧就读本地版本与项目库：没装过是空，装过必须看得见，不许等在途动作后
			go func() {
				<-life.Done()
				mgr.StopAll()
			}()
		}
		pending := op.done != nil
		op.poll()
		list.poll()
		if pending && op.done == nil {
			progress = nil
			if manualDownload {
				manualDownload, manualNote = false, op.status
			} else if downloadVer != "" && strings.HasPrefix(op.status, "失败：") {
				downloadFail = strings.TrimPrefix(op.status, "失败：")
			} else if downloadVer != "" {
				downloadFail = "" // 成功换绿档，取消不留红
			}
		}
		if pending && op.done == nil {
			refresh()
		}
		busy := op.done != nil
		managementPage(c, spec.AppFrpc, "手动管理", spec.AppFrpc, "以项目为单位管理 fatedier/frp 官方 Windows amd64 客户端：一份配置 = 一个项目 = 一个实例；配置由归墟生成并保存在数据目录，安装与校验不会启动隧道。", &managementTabs{Tab: &tab}, func(active string) {
			if active == gxui.VersionsTab {
				runningVer := map[string]bool{}
				for _, p := range db.projects {
					if p.Version != "" && mgr.Running(p.ID) {
						runningVer[p.Version] = true
					}
				}
				managementSection(c, "版本托管", func() {
					if list.status == "" && !busy {
						loadList() // 进标签首帧自动拉上游（幂等：在途/已完都不重发）
					}
					vt := gxui.VersionTable{
						Loading: list.done != nil,
						Source:  "https://github.com/fatedier/frp",
					}
					switch {
					case list.status == "已完成":
						if !releasesAt.IsZero() {
							vt.FetchedAt = releasesAt.Format("2006-01-02 15:04")
						}
						if len(list.value) == 0 {
							vt.Notice = "上游近 60 条发布里没有可托管的 Windows amd64 稳定版（需官方 SHA-256 归档）"
						}
					case list.status != "":
						vt.FetchErr = strings.TrimPrefix(list.status, "失败：")
					}
					vt.Rows = frpcVersionRows(list.value, versions, selected, runningVer, store)
					if downloadVer != "" {
						if op.done != nil && progress != nil && !manualDownload {
							vt.Progress = map[string]int{downloadVer: progress.Percent()}
						}
						if downloadFail != "" {
							vt.Failed = map[string]string{downloadVer: downloadFail}
						}
					}
					vt.OnInstall = startDownload
					vt.OnCancelInstall = func(string) { op.cancel() }
					vt.OnOpenURL = func(url string) {
						openNote = ""
						if err := procexec.OpenRelease(url); err != nil {
							openNote = "无法打开发布页：" + err.Error()
						}
					}
					vt.Content(c, func() {
						if len(versions) > 0 {
							gxui.Badge(c, "本地 "+strconv.Itoa(len(versions))+" 个版本", gxui.BadgeNeutral)
						}
						if list.status != "" && gxui.Button(c.Key("refresh"), "刷新版本列表", gxui.ButtonToolbar).Disabled(list.done != nil || busy).Clicked() {
							loadList()
						}
					})
					if openNote != "" {
						ui.Wrap(c, openNote).Muted()
					}
					ui.Divider(c).FillWidth()
					ui.Text(c, "手输标签兜底（列表之外的历史版本）").Bold()
					ui.TextField(c.Key("tag"), &tag, "官方版本标签", "v0.71.0")
					if gxui.Button(c.Key("install"), "下载并校验官方版本", gxui.ButtonToolbar).Outline().Disabled(busy).Clicked() {
						v := strings.TrimSpace(tag)
						current := new(gxui.DownloadProgress)
						progress, manualDownload, manualNote = current, true, ""
						downloadVer, downloadFail = "", ""
						op.start(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) {
							return "", store.installTag(ctx, v, nanaGet, fetch, func(n, t int64) {
								if current.Report(n, t) {
									inv.Invalidate()
								}
							})
						})
					}
					if manualDownload && op.done != nil && progress != nil {
						progress.View(c)
						if gxui.Button(c.Key("cancel-dl"), "取消下载", gxui.ButtonInline).Outline().Clicked() {
							op.cancel()
						}
					}
					if manualNote != "" {
						ui.Wrap(c, "官方版本下载："+manualNote).Muted()
					}
					if len(versions) > 0 {
						ui.Divider(c).FillWidth()
						ui.Text(c, "新项目默认版本").Bold()
						ui.Wrap(c, "「新建项目」默认绑定这里的所选版本（每个项目可在编辑里改绑）。").Muted().FontSize(12)
						for _, v := range versions {
							if gxui.Button(c.Key(v), "选择 "+v, gxui.ButtonInline).Outline().Disabled(busy || selected == v).Clicked() {
								selected = v
							}
						}
					}
				})
				return
			}
			managementSection(c, "穿透项目", func() {
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "项目列表").Bold().Grow(1)
					if len(db.projects) > 0 {
						gxui.Badge(c, strconv.Itoa(len(db.projects))+" 个项目", gxui.BadgeNeutral)
					}
					if gxui.Button(c.Key("new"), "新建项目", gxui.ButtonToolbar).Outline().Disabled(busy || editing >= 0).Clicked() {
						editing, draft = 0, newFrpcDraft(selected)
					}
				})
				if db.loadErr != nil {
					ui.Wrap(c, "项目库读取失败（已拒写防覆盖）："+db.loadErr.Error()).Color(c.Theme().Danger)
				}
				if op.status != "" && busy {
					ui.Wrap(c, op.status).Muted()
				}
				if len(db.projects) == 0 && editing < 0 {
					ui.Wrap(c, "还没有项目：点「新建项目」结构化配置，或在下方导入本机 TOML。").Muted()
				}
				if editing >= 0 {
					frpcEditorCard(c, &draft, versions, saveDraft, func() { editing = -1 })
				}
				for i, p := range db.projects {
					row := c.Key(fmt.Sprintf("project-%d", i))
					snap := mgr.Snapshot(p.ID)
					ui.Row(row).FillWidth().Items(ui.Center).Gap(8).Children(func() {
						ui.Column(row).Grow(1).Shrink(1).Children(func() {
							ui.Text(row, p.Name).Bold().Ellipsis()
							ui.Text(row, fmt.Sprintf("%s:%d · %d 条规则 · 版本 %s", p.Server.Addr, p.Server.Port, len(p.Proxies), frpcOrNone(p.Version))).FontSize(12).Muted().Ellipsis()
						})
						frpcStateBadge(row, snap)
						switch snap.State {
						case "running", "starting":
							if gxui.Button(row.Key("stop"), "停止", gxui.ButtonInline).DestructiveOutline().Disabled(busy).Clicked() {
								id, name := p.ID, p.Name
								op.start(inv.Invalidate, 30*time.Second, func(context.Context) (string, error) {
									return "已停止 " + name, mgr.Stop(id)
								})
							}
						default:
							if gxui.Button(row.Key("start"), "启动", gxui.ButtonInline).Disabled(busy).Clicked() {
								startProject(p)
							}
						}
						if gxui.Button(row.Key("logs"), "日志", gxui.ButtonInline).Ghost().Clicked() {
							drawerID = p.ID
						}
						if gxui.Button(row.Key("edit"), "编辑", gxui.ButtonInline).Ghost().Disabled(busy || editing >= 0).Clicked() {
							editing, draft = i+1, draftFrom(p)
						}
						if confirmDel == p.ID {
							if gxui.Button(row.Key("confirm"), "确认删除", gxui.ButtonInline).DestructiveOutline().Clicked() {
								if err := mgr.Stop(p.ID); err != nil {
									msg = "停止失败：" + err.Error()
								} else {
									db.projects = append(db.projects[:i], db.projects[i+1:]...)
									if drawerID == p.ID {
										drawerID = ""
									}
									if err := db.save(); err != nil {
										msg = "删除后保存失败：" + err.Error()
									}
								}
								confirmDel = ""
							}
							if gxui.Button(row.Key("keep"), "保留", gxui.ButtonInline).Ghost().Clicked() {
								confirmDel = ""
							}
						} else if gxui.Button(row.Key("del"), "删除", gxui.ButtonInline).Ghost().Disabled(busy || editing >= 0).Clicked() {
							confirmDel = p.ID
						}
					})
					ui.Divider(c).FillWidth()
				}
				if msg != "" {
					ui.Wrap(c, msg).Muted()
				}
				if drawerID != "" {
					name := drawerID
					for _, p := range db.projects {
						if p.ID == drawerID {
							name = p.Name
						}
					}
					ui.Divider(c).FillWidth()
					ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "运行日志 · "+name).Bold().Grow(1)
						if snap := mgr.Snapshot(drawerID); snap.Conn != "" && snap.Conn != "idle" {
							ui.Text(c, frpcConnText(snap.Conn)).Muted().FontSize(12)
						}
						if gxui.Button(c.Key("close-log"), "关闭", gxui.ButtonInline).Ghost().Clicked() {
							drawerID = ""
						}
					})
					lines := mgr.Logs(drawerID, 200)
					if len(lines) == 0 {
						ui.Wrap(c, "暂无输出（启动或重启后这里有内容）。").Muted()
					}
					for j, ln := range lines {
						ui.Text(c.KeyInt(j), ln).Mono().FontSize(12).Ellipsis()
					}
				}
				ui.Divider(c).FillWidth()
				ui.Text(c, "从本机 TOML 导入").Bold()
				ui.TextField(c.Key("import"), &importPath, "TOML 文件路径", path)
				ui.Flow(c).Gap(8).Items(ui.Center).Children(func() {
					if gxui.Button(c.Key("do-import"), "导入项目", gxui.ButtonToolbar).Outline().Disabled(busy || editing >= 0).Clicked() {
						file, err := frpcConfig(importPath)
						if err != nil {
							msg = err.Error()
						} else if raw, rerr := os.ReadFile(file); rerr != nil {
							msg = "读取失败：" + rerr.Error()
						} else if parsed, perr := frpcParseTOML(string(raw)); perr != nil {
							msg = "导入失败：" + perr.Error()
						} else {
							parsed.ID, parsed.Name = newFrpcID(), strings.TrimSuffix(filepath.Base(file), ".toml")
							parsed.Version, parsed.CreatedAt, parsed.UpdatedAt = selected, time.Now().Format("2006-01-02 15:04:05"), ""
							db.projects = append(db.projects, parsed)
							if serr := db.save(); serr != nil {
								msg = "导入后保存失败：" + serr.Error()
							} else {
								msg = "已导入为项目 " + parsed.Name + "。"
							}
						}
					}
					if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
						if gxui.Button(c.Key("template"), "生成模板配置", gxui.ButtonToolbar).Outline().Disabled(busy).Clicked() {
							if err := frpcWriteTemplate(path); err != nil {
								msg = "生成模板失败：" + err.Error()
							} else {
								msg = "模板已写入归墟数据目录，按你的服务器改好后导入。"
							}
						}
					}
				})
			})
		})
	}
}

// ---- 状态与文案 ----

func frpcOrNone(s string) string {
	if s == "" {
		return "未绑定"
	}
	return s
}

func frpcConnText(conn string) string {
	switch conn {
	case "connecting":
		return "连接中"
	case "connected":
		return "已连接"
	case "auth_failed":
		return "认证失败"
	case "reconnecting":
		return "重连中"
	case "error":
		return "错误"
	default:
		return ""
	}
}

func frpcUptime(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
	}
}

// frpcStateBadge 是项目行的状态徽标：运行档带连接状态与时长；失败带原因。
func frpcStateBadge(c ui.C, s frpcSnap) {
	switch s.State {
	case "running":
		txt := "运行中"
		if ct := frpcConnText(s.Conn); ct != "" {
			txt += " · " + ct
		}
		if !s.StartedAt.IsZero() {
			txt += " · " + frpcUptime(time.Since(s.StartedAt))
		}
		gxui.Badge(c, txt, gxui.BadgeAccent)
	case "starting":
		gxui.Badge(c, "启动中", gxui.BadgeNeutral)
	case "failed":
		gxui.Badge(c, "失败", gxui.BadgeDanger)
		if s.Err != "" {
			ui.Text(c, s.Err).FontSize(12).Color(c.Theme().Danger).Ellipsis()
		}
	default:
		gxui.Badge(c, "未运行", gxui.BadgeNeutral)
	}
}

// ---- 编辑器草稿（字符串数值位，保存时统一换算校验）----

type frpcProxyDraft struct {
	name, typ, localIP, localPort, remotePort, subdomain, domains, secret, serverName, bindAddr, bindPort, hostRewrite, ppv, bandwidth string
	visitor, encrypt                                                                                                                   bool
}

type frpcProjectDraft struct {
	name, addr, port, token, protocol, proxyURL, logLevel, version string
	tls, encrypt, compress                                         bool
	proxies                                                        []frpcProxyDraft
}

func newFrpcDraft(version string) frpcProjectDraft {
	return frpcProjectDraft{port: "7000", protocol: "tcp", logLevel: "info", version: version}
}

func draftFrom(p frpcProject) frpcProjectDraft {
	d := frpcProjectDraft{
		name: p.Name, addr: p.Server.Addr, port: strconv.Itoa(p.Server.Port), token: p.Server.Token,
		protocol: orDefault(p.Server.Protocol, "tcp"), proxyURL: p.Server.ProxyURL,
		logLevel: orDefault(p.Server.LogLevel, "info"), version: p.Version,
		tls: p.Server.TLS, encrypt: p.Server.Encrypt, compress: p.Server.Compress,
	}
	for _, pr := range p.Proxies {
		d.proxies = append(d.proxies, frpcProxyDraft{
			name: pr.Name, typ: pr.Type, visitor: pr.Visitor, localIP: pr.LocalIP,
			localPort: itoaOrEmpty(pr.LocalPort), remotePort: itoaOrEmpty(pr.RemotePort),
			subdomain: pr.Subdomain, domains: pr.Domains, secret: pr.SecretKey,
			serverName: pr.ServerName, bindAddr: pr.BindAddr, bindPort: itoaOrEmpty(pr.BindPort),
			hostRewrite: pr.HostRewrite, ppv: pr.PPVersion, bandwidth: pr.Bandwidth, encrypt: pr.Encrypt,
		})
	}
	return d
}

func itoaOrEmpty(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// toProject 换算 + 全量校验：以生成一遍 TOML 为最终闸（规则级校验全复用）。
func (d *frpcProjectDraft) toProject() (frpcProject, error) {
	if strings.TrimSpace(d.name) == "" {
		return frpcProject{}, errors.New("项目名必填")
	}
	port, err := frpcDraftPort(d.port, 7000)
	if err != nil {
		return frpcProject{}, fmt.Errorf("服务端端口：%w", err)
	}
	p := frpcProject{
		Name: strings.TrimSpace(d.name),
		Server: frpcServer{
			Addr: strings.TrimSpace(d.addr), Port: port, Token: d.token,
			Protocol: d.protocol, ProxyURL: strings.TrimSpace(d.proxyURL),
			TLS: d.tls, Encrypt: d.encrypt, Compress: d.compress, LogLevel: d.logLevel,
		},
		Version: d.version,
	}
	for i, pr := range d.proxies {
		local, err := frpcDraftPort(pr.localPort, 0)
		if err != nil {
			return frpcProject{}, fmt.Errorf("第 %d 条规则本地端口：%w", i+1, err)
		}
		remote, err := frpcDraftPort(pr.remotePort, 0)
		if err != nil {
			return frpcProject{}, fmt.Errorf("第 %d 条规则远程端口：%w", i+1, err)
		}
		bind, err := frpcDraftPort(pr.bindPort, 0)
		if err != nil {
			return frpcProject{}, fmt.Errorf("第 %d 条规则绑定端口：%w", i+1, err)
		}
		p.Proxies = append(p.Proxies, frpcProxy{
			Name: strings.TrimSpace(pr.name), Type: pr.typ, Visitor: pr.visitor,
			LocalIP: strings.TrimSpace(pr.localIP), LocalPort: local, RemotePort: remote,
			Subdomain: strings.TrimSpace(pr.subdomain), Domains: pr.domains, SecretKey: pr.secret,
			ServerName: strings.TrimSpace(pr.serverName), BindAddr: strings.TrimSpace(pr.bindAddr), BindPort: bind,
			HostRewrite: pr.hostRewrite, PPVersion: pr.ppv, Bandwidth: strings.TrimSpace(pr.bandwidth), Encrypt: pr.encrypt,
		})
	}
	if _, err := frpcGenerateTOML(&p); err != nil {
		return frpcProject{}, err
	}
	return p, nil
}

func frpcDraftPort(s string, def int) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 65535 {
		return 0, fmt.Errorf("%q 不是 0–65535 的端口", s)
	}
	return n, nil
}

// frpcField 是小标签 + 输入框：viva 的浮层标签在空值未聚焦时不显形，
// 表单必须自带看得见的字段名（端口页「本机 TOML 配置文件路径」同口径）。
func frpcField(c ui.C, label string, value *string, ph string, width float32) ui.Box {
	return ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(12).Muted()
		ui.TextField(c, value, label, ph).Width(width)
	})
}

// frpcLabeledPick 是小标签 + 下拉。
func frpcLabeledPick[T comparable](c ui.C, label string, value *T, items []T, text func(T) string, width float32) ui.Box {
	return ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(12).Muted()
		ui.Select(c, value, items, text).Width(width)
	})
}

// frpcVersionItems 是绑定版本下拉的候选：空档（未绑定）+ 本地已装版本；
// 已绑但本地被删的版本也要显形，不许静默解绑。
func frpcVersionItems(versions []string, current string) []string {
	out := append([]string{""}, versions...)
	if current != "" {
		for _, v := range out {
			if v == current {
				return out
			}
		}
		out = append(out, current)
	}
	return out
}

// frpcEditorCard 是结构化编辑器：服务端一段、规则逐条带框卡（字段按类型条件出现）。
func frpcEditorCard(c ui.C, d *frpcProjectDraft, versions []string, save, cancel func()) {
	ui.Divider(c).FillWidth()
	ui.Text(c, "项目编辑").Bold()
	ui.Wrap(c, "保存只写项目库；启动前才生成 TOML 并过 frpc 官方校验闸。").Muted().FontSize(12)
	ui.Text(c, "服务端").Bold()
	ui.Flow(c).Gap(8).Items(ui.End).Children(func() {
		frpcField(c.Key("d-name"), "项目名称", &d.name, "家里内网", 220).Grow(1)
		frpcField(c.Key("d-addr"), "服务端地址", &d.addr, "frp.example.com", 220).Grow(1)
		frpcField(c.Key("d-port"), "端口", &d.port, "7000", 90)
	})
	ui.Flow(c).Gap(8).Items(ui.End).Children(func() {
		frpcField(c.Key("d-token"), "鉴权 Token（与 frps 一致）", &d.token, "", 220).Grow(1)
		frpcField(c.Key("d-proxy"), "经由代理连服务端（可空）", &d.proxyURL, "socks5://127.0.0.1:7890", 220).Grow(1)
	})
	ui.Flow(c).Gap(8).Items(ui.End).Children(func() {
		frpcLabeledPick(c.Key("d-proto"), "传输协议", &d.protocol, []string{"tcp", "kcp", "quic", "websocket", "wss"}, strings.ToUpper, 120)
		frpcLabeledPick(c.Key("d-log"), "日志级别", &d.logLevel, []string{"trace", "debug", "info", "warn", "error"}, strings.ToUpper, 110)
		vitems := frpcVersionItems(versions, d.version)
		frpcLabeledPick(c.Key("d-ver"), "绑定版本", &d.version, vitems, func(v string) string {
			if v == "" {
				return "未绑定版本"
			}
			return v
		}, 130)
	})
	ui.Flow(c).Gap(12).Items(ui.Center).Children(func() {
		ui.Checkbox(c.Key("d-tls"), &d.tls, "TLS 加密传输")
		ui.Checkbox(c.Key("d-enc"), &d.encrypt, "全部隧道传输加密")
		ui.Checkbox(c.Key("d-cmp"), &d.compress, "全部隧道压缩")
	})
	for i := 0; i < len(d.proxies); i++ {
		if frpcRuleCard(c, &d.proxies[i], i) {
			d.proxies = append(d.proxies[:i], d.proxies[i+1:]...)
			i--
		}
	}
	ui.Flow(c).Gap(8).Items(ui.Center).Children(func() {
		if gxui.Button(c.Key("add-rule"), "添加隧道规则", gxui.ButtonInline).Outline().Clicked() {
			d.proxies = append(d.proxies, frpcProxyDraft{typ: "tcp", localIP: "127.0.0.1"})
		}
		if gxui.Button(c.Key("d-save"), "保存项目", gxui.ButtonPrimary).Clicked() {
			save()
		}
		if gxui.Button(c.Key("d-cancel"), "取消", gxui.ButtonInline).Ghost().Clicked() {
			cancel()
		}
	})
}

// frpcRuleCard 一条规则的带框卡：字段按类型/访客端条件出现（hanxi 编辑器同口径）；
// 返回是否被删除。
func frpcRuleCard(c ui.C, r *frpcProxyDraft, i int) bool {
	key := c.Key(fmt.Sprintf("rule-%d", i))
	removed := false
	ui.Column(key).FillWidth().Gap(6).Pad(10).Radius(8).Border(1, c.Theme().Border).Children(func() {
		ui.Row(key).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(key, fmt.Sprintf("隧道规则 %d", i+1)).Bold()
			frpcLabeledPick(key.Key("type"), "类型", &r.typ, []string{"tcp", "udp", "http", "https", "stcp", "xtcp"}, strings.ToUpper, 100)
			ui.Checkbox(key.Key("visitor"), &r.visitor, "访客端")
			ui.Spacer(key).Grow(1)
			if gxui.Button(key.Key("del"), "删规则", gxui.ButtonInline).Ghost().Clicked() {
				removed = true
			}
		})
		ui.Flow(key).Gap(8).Items(ui.End).Children(func() {
			frpcField(key.Key("name"), "规则名称", &r.name, "ssh", 150)
			if r.visitor {
				frpcField(key.Key("server"), "目标规则名", &r.serverName, "对端 stcp/xtcp 规则名", 170)
				frpcField(key.Key("bindaddr"), "本地监听", &r.bindAddr, "127.0.0.1", 130)
				frpcField(key.Key("bindport"), "绑定端口", &r.bindPort, "6022", 90)
			} else {
				frpcField(key.Key("lip"), "本地地址", &r.localIP, "127.0.0.1", 130)
				frpcField(key.Key("lport"), "本地端口", &r.localPort, "22", 90)
				if r.typ == "tcp" || r.typ == "udp" {
					frpcField(key.Key("rport"), "远程端口", &r.remotePort, "6022", 90)
				}
				if r.typ == "http" || r.typ == "https" {
					frpcField(key.Key("sub"), "二级域名", &r.subdomain, "demo", 130)
					frpcField(key.Key("domains"), "自定义域名（逗号分隔）", &r.domains, "a.com,b.com", 190).Grow(1)
					frpcField(key.Key("host"), "Host 头重写", &r.hostRewrite, "可空", 140)
				}
				if r.typ == "stcp" || r.typ == "xtcp" {
					frpcField(key.Key("secret"), "共享密钥", &r.secret, "与对端一致", 190)
				}
			}
		})
		ui.Flow(key).Gap(8).Items(ui.Center).Children(func() {
			if !r.visitor && (r.typ == "tcp" || r.typ == "udp") {
				frpcLabeledPick(key.Key("ppv"), "真实 IP 透传", &r.ppv, []string{"", "v1", "v2"}, func(v string) string {
					if v == "" {
						return "关"
					}
					return v
				}, 90)
			}
			frpcField(key.Key("bw"), "带宽限速", &r.bandwidth, "1MB", 100)
			ui.Checkbox(key.Key("enc"), &r.encrypt, "本条加密")
		})
	})
	return removed
}

func frpcConfig(raw string) (string, error) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if !filepath.IsAbs(p) || len(filepath.VolumeName(p)) != 2 || !strings.EqualFold(filepath.Ext(p), ".toml") {
		return "", errors.New("请选择本机盘符上的绝对 TOML 路径")
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("配置文件不存在或不是普通文件")
	}
	return p, nil
}

func frpcVerify(ctx context.Context, exe, file string) error {
	cmd := exec.CommandContext(ctx, exe, "verify", "-c", file)
	cmd.Dir = filepath.Dir(file)
	if cmd.Run() != nil {
		return errors.New("配置校验失败，请检查所选版本与配置内容")
	}
	return nil
}

// frpcLaunch 先过官方 verify 闸再拉实例：校验不过的配置到不了进程。
func frpcLaunch(ctx context.Context, mgr *frpcManager, id, exe, cfg, name, token string) (string, error) {
	if err := frpcVerify(ctx, exe, cfg); err != nil {
		return "", err
	}
	return "已启动 " + name, mgr.Start(id, exe, cfg, []string{token})
}

// frpcDefaultConfig 是配置的归墟自家位置：<数据根>\data\frpc\frpc.toml
// （data/<功能> 布局口径；不预设 C 盘路径，机主换盘搬家跟着数据根走）。
func frpcDefaultConfig(root string) string {
	return filepath.Join(root, "data", spec.AppFrpc, "frpc.toml")
}

// frpcTemplateText 是首次生成用的最小模板：只给骨架注释，隧道由机主自己填。
const frpcTemplateText = `# 归墟 frpc 模板 —— 填好服务器地址后回本页「从本机 TOML 导入」。
serverAddr = "127.0.0.1"
serverPort = 7000

# 示例隧道（按需取消注释并修改）：
# [[proxies]]
# name = "ssh"
# type = "tcp"
# localIP = "127.0.0.1"
# localPort = 22
# remotePort = 6022
`

// frpcWriteTemplate 只在缺席时生成（O_EXCL）：已有配置一个字节都不碰。
func frpcWriteTemplate(p string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(frpcTemplateText)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// frpcVersionRows 把远程清单换算成统一版本表的行（装配层一行转换，托管表
// rowsToUI 同纪律：格式化与状态判定在装配层做完，界面组件只搬运）。
func frpcVersionRows(rels []frpcRelease, versions []string, selected string, runningVer map[string]bool, store frpcStore) []gxui.VersionRow {
	out := make([]gxui.VersionRow, 0, len(rels))
	for _, rel := range rels {
		r := gxui.VersionRow{
			Version:    strings.TrimPrefix(rel.tag, "v"),
			Tag:        rel.tag,
			SizeText:   ledger.SizeText(rel.size),
			Published:  rel.date,
			DigestHex:  rel.digest,
			DigestText: "官方摘要",
			Asset:      rel.asset.Name,
			ArchText:   "x64",
			FormText:   "zip",
			ReleaseURL: "https://github.com/fatedier/frp/releases/tag/" + rel.tag,
		}
		version := frpcCanonicalVersion(rel.tag)
		for _, v := range versions {
			if v != version {
				continue
			}
			r.Installed = true
			r.Active = v == selected
			r.Running = runningVer[v]
			if fi, err := os.Stat(filepath.Join(store.root, v, "frpc.exe")); err == nil && fi.Mode().IsRegular() {
				r.InstallSizeText = ledger.SizeText(fi.Size())
			}
			break
		}
		out = append(out, r)
	}
	return out
}
