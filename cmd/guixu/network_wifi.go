package main

import (
	"context"
	"fmt"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/wifiprofiles"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

func newWifiView(ctx context.Context, inv *app.Invalidator) func(ui.C) {
	return wifiView(ctx, wifiprofiles.Networks, wifiprofiles.ReadShare, ui.SetClipboardText, func(fn func()) { inv.Post(fn) })
}

func wifiView(ctx context.Context, load func() ([]wifiprofiles.Network, error), read func(wifiprofiles.Network) (wifiprofiles.Share, error), copyText func(string) error, enqueue func(func())) func(ui.C) {
	post := func(apply func()) {
		enqueue(func() {
			if ctx.Err() == nil {
				apply()
			}
		})
	}
	var modal bool
	var qrPassword string
	var savedPasswords map[wifiprofiles.Network]wifiprofiles.Share
	var qr ui.Bitmap
	var sharing, notice string
	var names []wifiprofiles.Network
	unreadable := map[wifiprofiles.Network]string{}
	var msg, openErr string
	var started, busy bool
	return func(c ui.C) {
		wide := c.Bounds().Width >= 800
		// 页头与滚动区与托管页同源；单页工具无版本标签，Tabs 缺席即不画。
		shell := gx.PageShell{
			ID:      spec.FeatureWiFi,
			Kind:    "网络工具",
			Title:   "Wi-Fi 密码",
			Summary: "当前连接的网络排在最前，密码直接显示。",
			Scroll:  func(string) string { return "滚动 Wi-Fi 网络列表" },
		}
		shell.View(c, func(string) {
			reload := false
			ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				reload = ui.Button(c.Key("refresh"), "刷新列表").Outline().Disabled(busy).Clicked()
			})
			if !started || reload {
				savedPasswords = nil
				clear(unreadable)
				openErr, notice = "", ""
				started = true
				busy = true
				msg = "读取中…"
				go func() {
					ns, err := load()
					saved := make(map[wifiprofiles.Network]wifiprofiles.Share)
					failed := make(map[wifiprofiles.Network]string)
					if err == nil {
						for _, n := range ns {
							if ctx.Err() != nil {
								return
							}
							s, e := read(n)
							if e != nil {
								failed[n] = e.Error()
							} else {
								saved[n] = s
							}
						}
					}
					post(func() {
						names = ns
						busy = false
						msg = ""
						savedPasswords, unreadable = saved, failed
						var connected bool
						for _, n := range ns {
							if n.Connected {
								connected = true
								break
							}
						}
						if !connected {
							for _, n := range ns {
								if n.ConnectionError != "" {
									notice = "Windows 无法确认当前连接：" + n.ConnectionError
									break
								}
							}
						}
						if err != nil {
							msg = "无法读取无线网络列表：" + err.Error()
						}
					})
				}()
			}
			if notice != "" {
				ui.Wrap(c, notice)
			}
			listTitle := "已保存的 Wi-Fi 网络"
			if started && !busy && msg == "" {
				listTitle = fmt.Sprintf("已保存的 Wi-Fi 网络 · %d 个", len(names))
			}
			gx.SectionCard(c, listTitle, func() {
				if openErr != "" {
					ui.Wrap(c, openErr).Color(c.Theme().Danger)
				}
				if msg != "" {
					ui.Wrap(c, msg)
					return
				}
				if len(names) == 0 {
					ui.Wrap(c, "未发现已保存的无线网络。")
					ui.Wrap(c, "本机无无线网卡或 WLAN 服务未启动时，列表可能为空。").Muted()
					return
				}
				if wide {
					ui.Row(c).FillWidth().PadX(12).Gap(12).Children(func() {
						ui.Text(c, "网络名称 (SSID)").Grow(1).Muted()
						ui.Text(c, "密码").Grow(1).Muted()
						ui.Text(c, "操作").Width(260).Muted()
					})
				}
				for i, n := range names {
					k := c.KeyInt(i)
					var row ui.Box
					if wide {
						row = ui.Row(k).Items(ui.Center)
					} else {
						row = ui.Column(k)
					}
					row.FillWidth().Gap(12).Pad(12).Radius(8).Background(c.Theme().Card).Border(1, c.Theme().Border).Shadow(ui.ShadowXS).Children(func() {
						identity := ui.Column(k).Gap(4)
						if wide {
							identity = identity.Grow(1)
						} else {
							identity = identity.FillWidth()
						}
						s, readable := savedPasswords[n]
						identity.Children(func() {
							name := ui.Wrap(k, n.Name)
							if n.Connected {
								name.Bold()
							}
							ui.Wrap(k, n.Adapter).Muted()
							if n.Connected {
								ui.Text(k, "当前连接").Muted()
							}
						})
						value := "不可读取"
						switch {
						case unreadable[n] != "":
							value = "不可读取：" + unreadable[n]
						case !readable:
							value = "—"
						case s.Password == "":
							value = "无密码"
						default:
							value = s.Password
						}
						field := ui.Wrap(k, "密码："+value)
						if wide {
							field.Grow(1)
						} else {
							field.FillWidth()
						}
						if unreadable[n] != "" {
							field.Color(c.Theme().Danger)
						}
						actions := ui.Flow(k).Gap(4)
						if wide {
							actions = actions.Width(260)
						}
						actions.Children(func() {
							copyPass := false
							if readable && s.Password != "" {
								copyPass = ui.Button(k.Key("copy-pass"), "复制密码").Ghost().Clicked()
							}
							showQR := ui.Button(k.Key("show-qr"), "手机扫码").Disabled(!readable).Clicked()
							if copyPass {
								openErr, notice = "", ""
								pw := s.Password
								post(func() {
									if err := copyText(pw); err != nil {
										openErr = err.Error()
									} else {
										notice = "密码已复制到系统剪贴板"
									}
								})
							}
							if showQR {
								openErr, notice = "", ""
								if img, err := wifiQR(s); err != nil {
									openErr = err.Error()
								} else {
									qr, sharing, qrPassword = img, s.SSID, s.Password
									if qrPassword == "" {
										qrPassword = "无密码"
									}
									modal = true
								}
							}
						})
					})
				}
			})
		})
		if modal {
			ui.Modal(c.Key("wifi-share-dialog"), &modal, "扫码连接："+sharing, ui.ModalSpec{Width: 380, Height: 420}, func() {
				ui.Column(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Image(c, qr).Size(float32(qr.Width), float32(qr.Height))
					ui.Wrap(c, sharing).Bold()
					ui.Wrap(c, "密码："+qrPassword)
					ui.Wrap(c, "仅向受信任的人展示此二维码。").Muted()
				})
			}, func() {
				if ui.Button(c.Key("hide-qr"), "关闭二维码").Clicked() {
					modal = false
				}
			})
			if !modal {
				qr = ui.Bitmap{}
				sharing = ""
				qrPassword = ""
			}
		}
	}
}
