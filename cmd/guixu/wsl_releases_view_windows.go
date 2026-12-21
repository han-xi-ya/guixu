package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

func newWslReleasesView(inv *app.Invalidator) func(ui.C) {
	type result struct {
		releases []wslRelease
		page     int
		next     bool
		path     string
		report   string
		err      error
	}
	done := make(chan result, 1)
	var cancel context.CancelFunc
	var releases []wslRelease
	var received atomic.Int64
	var size int64
	var savedPath string
	report := "尚未比较本机与官方版本。"
	page, next := 1, false
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	}
	dir, _ := os.UserHomeDir()
	status := "从 Microsoft 的 WSL 发布仓库获取版本。下载后不会启动 MSI。"
	compare := func() {
		ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
		cancel, report = stop, "正在比较版本…"
		go func() {
			probe, end := context.WithTimeout(ctx, 5*time.Second)
			out, err := lifecycleRun(probe, "wsl.exe", "--version")
			if probe.Err() != nil {
				err = probe.Err()
			}
			end()
			msg := wslVersionReport(ctx, out, err, wslFetchPage)
			done <- result{report: msg, err: ctx.Err()}
			inv.Invalidate()
		}()
	}
	fetch := func(p int) {
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		status = "正在获取官方版本…"
		go func() {
			rs, more, err := wslFetchPage(ctx, p)
			done <- result{releases: rs, page: p, next: more, err: err}
			inv.Invalidate()
		}()
	}
	save := func(tag string, a wslMSI, dest string) {
		savedPath = ""
		ctx, stop := context.WithCancel(context.Background())
		cancel, size, status = stop, a.Size, "正在下载并校验 "+a.Name
		received.Store(0)
		go func() {
			err := wslSaveMSI(ctx, wslHTTP, tag, a, dest, func(n int64) { received.Store(n); inv.Invalidate() })
			done <- result{path: filepath.Join(dest, a.Name), err: err}
			inv.Invalidate()
		}()
	}
	open := func(raw string) {
		if err := app.OpenURL(raw); err != nil {
			status = err.Error()
		}
	}
	return func(c ui.C) {
		select {
		case r := <-done:
			cancel()
			cancel, size = nil, 0
			switch {
			case r.report != "":
				report = r.report
				if errors.Is(r.err, context.Canceled) {
					report = "版本比较已取消"
				}
			case errors.Is(r.err, context.Canceled):
				status = "已取消"
			case r.err != nil:
				status = "操作失败：" + r.err.Error()
			case r.page != 0:
				page, next, releases = r.page, r.next, r.releases
				status = fmt.Sprintf("第 %d 页 · %d 个版本", page, len(releases))
			default:
				status = "SHA-256 校验通过，已保存：" + r.path + "（未执行）"
				savedPath = r.path
			}
		default:
		}
		// 本面板挂在 WSL 工作台的 PageShell 里（「WSL 本体」组的版本管理标签），
		// 页头归工作台外壳统一画；这里按托管页同款卡片分组，不再自带第二份头。
		managementSection(c, "WSL 官方版本", func() {
			ui.Wrap(c, "仅从 Microsoft/WSL 下载，校验 SHA-256，不覆盖已有文件。").Muted().FontSize(12)
			ui.Flow(c.Key("compare-row")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				if gx.Button(c.Key("compare"), "比较本机与官方版本", gx.ButtonToolbar).Outline().Disabled(cancel != nil).Clicked() {
					compare()
				}
				if gx.Button(c.Key("docs"), "官方文档", gx.ButtonToolbar).Outline().Clicked() {
					open("https://learn.microsoft.com/windows/wsl/")
				}
				if gx.Button(c.Key("site"), "官方发布页", gx.ButtonToolbar).Outline().Clicked() {
					open(wslReleaseSite)
				}
			})
			wslSoftBox(c.Key("compare-report"), func(c ui.C) {
				ui.Wrap(c, report).FontSize(12)
			})
			ui.Divider(c).FillWidth()
			ui.Flow(c.Key("arch-row")).FillWidth().Gap(10).Items(ui.Center).Children(func() {
				ui.Text(c, "下载架构").FontSize(12).Muted()
				ui.Choice(c.Key("arch"), &arch, []string{"x64", "arm64"}, nil).Disabled(cancel != nil)
			})
			wslField(c.Key("dest"), "保存到已有目录", &dir, "绝对路径", 0)
			ui.Flow(c.Key("fetch-actions")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				if gx.Button(c.Key("refresh"), "获取 / 刷新列表", gx.ButtonToolbar).Disabled(cancel != nil).Clicked() {
					fetch(1)
				}
				if gx.Button(c.Key("prev"), "上一页", gx.ButtonToolbar).Outline().Disabled(cancel != nil || page == 1).Clicked() {
					fetch(page - 1)
				}
				if gx.Button(c.Key("next"), "下一页", gx.ButtonToolbar).Outline().Disabled(cancel != nil || !next).Clicked() {
					fetch(page + 1)
				}
				if cancel != nil && gx.Button(c.Key("stop"), "取消", gx.ButtonToolbar).Outline().Clicked() {
					cancel()
				}
			})
			switch {
			case strings.HasPrefix(status, "操作失败"):
				ui.Wrap(c, status).FontSize(12).Color(c.Theme().Danger)
			case strings.HasPrefix(status, "SHA-256"):
				ui.Wrap(c, status).FontSize(12).Color(c.Theme().Success)
			case status != "" && status != "从 Microsoft 的 WSL 发布仓库获取版本。下载后不会启动 MSI。":
				ui.Wrap(c, status).FontSize(12).Muted()
			}
			if savedPath != "" && gx.Button(c.Key("reveal"), "定位文件", gx.ButtonToolbar).Outline().Clicked() {
				if err := wslRevealFile(savedPath); err != nil {
					status = err.Error()
				}
			}
			if size > 0 {
				n := received.Load()
				ui.Progress(c, float32(n)/float32(size)).Label("下载进度").FillWidth()
				ui.Wrap(c, fmt.Sprintf("%d%% · %.1f / %.1f MiB", 100*n/size, float64(n)/(1<<20), float64(size)/(1<<20))).FontSize(12).Muted()
			}
		})
		if len(releases) > 0 {
			managementSection(c, fmt.Sprintf("官方发布列表 · 第 %d 页", page), func() {
				ui.Container(c.Key("releases-table")).FillWidth().Children(func() {
					wide := c.AtLeast(ui.Width(600))
					if wide {
						ui.Row(c.Key("th")).FillWidth().Gap(8).PadX(8).PadY(4).Radius(6).Background(c.Theme().Muted).Items(ui.Center).Children(func() {
							ui.Text(c, "版本").FontSize(11).Muted().Width(140)
							ui.Text(c, "安装包资产").FontSize(11).Muted().Grow(1)
							ui.Text(c, "说明").FontSize(11).Muted().Width(64)
						})
					}
					valid := 0
					for _, r := range releases {
						if r.Draft || !wslReleaseTag.MatchString(r.Tag) {
							continue
						}
						if valid > 0 {
							ui.Divider(c).FillWidth()
						}
						valid++
						k := c.Key("release:" + r.Tag)
						if wide {
							ui.Row(k).FillWidth().Items(ui.Start).Gap(8).PadX(8).PadY(6).Children(func() {
								ui.Column(k.Key("tag-col")).Width(140).Gap(2).Children(func() {
									ui.Text(k, r.Tag).Bold().Mono().Ellipsis()
									if r.Prerelease {
										gx.Badge(k, "预发布", gx.BadgeWarning)
									}
								})
								ui.Column(k.Key("assets-col")).Grow(1).Shrink(1).Gap(4).Children(func() {
									wslReleaseAssets(k, r, arch, cancel != nil, dir, save)
								})
								ui.Column(k.Key("notes-col")).Width(64).Children(func() {
									if gx.Button(k.Key("notes"), "发布说明", gx.ButtonInline).Ghost().Clicked() {
										open(wslTagPage(r.Tag))
									}
								})
							})
						} else {
							ui.Column(k).FillWidth().Gap(4).PadY(6).Children(func() {
								ui.Flow(k.Key("head")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
									ui.Text(k, r.Tag).Bold().Mono()
									if r.Prerelease {
										gx.Badge(k, "预发布", gx.BadgeWarning)
									}
									if gx.Button(k.Key("notes"), "发布说明", gx.ButtonInline).Ghost().Clicked() {
										open(wslTagPage(r.Tag))
									}
								})
								wslReleaseAssets(k, r, arch, cancel != nil, dir, save)
							})
						}
					}
					if valid == 0 {
						ui.Wrap(c, "本页没有可展示的正式发布版本。").Muted().FontSize(12)
					}
				})
			})
		}
	}
}

// wslReleaseAssets draws the MSI asset lines of one release for the chosen arch.
func wslReleaseAssets(c ui.C, r wslRelease, arch string, busy bool, dir string, save func(string, wslMSI, string)) {
	found := false
	for _, a := range r.Assets {
		if a.architecture(r.Tag) != arch {
			continue
		}
		found = true
		ak := c.Key("asset:" + a.Name)
		ui.Flow(ak).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(ak, a.Name).FontSize(12).Mono().Muted()
			ui.Text(ak, wslSizeText(a.Size)).FontSize(12).Muted()
			if a.checksum() == "" {
				ui.Wrap(ak, "无官方 SHA-256，不提供下载").FontSize(12).Color(c.Theme().WarningColor())
			} else if gx.Button(ak.Key("dl"), "下载 MSI", gx.ButtonInline).Outline().Disabled(busy).Clicked() {
				save(r.Tag, a, dir)
			}
		})
	}
	if !found {
		ui.Wrap(c, "此版本无 "+arch+" MSI").FontSize(12).Muted()
	}
}
