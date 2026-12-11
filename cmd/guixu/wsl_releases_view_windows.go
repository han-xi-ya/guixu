package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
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
			ui.Wrap(c, "仅从 Microsoft/WSL 下载，校验 SHA-256，不覆盖已有文件。").Muted()
			if ui.Button(c.Key("compare"), "比较本机与官方版本").Disabled(cancel != nil).Clicked() {
				compare()
			}
			ui.Wrap(c, report)
			ui.Flow(c).FillWidth().Gap(6).Children(func() {
				if ui.Button(c.Key("docs"), "官方文档").Clicked() {
					open("https://learn.microsoft.com/windows/wsl/")
				}
				if ui.Button(c.Key("site"), "官方发布页").Clicked() {
					open(wslReleaseSite)
				}
			})
			ui.Flow(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				for _, option := range []string{"x64", "arm64"} {
					if ui.Button(c.Key(option), option).Disabled(cancel != nil || arch == option).Clicked() {
						arch = option
					}
				}
				ui.Text(c, "当前架构："+arch)
			})
			ui.TextField(c.Key("dest"), &dir, "保存到已有目录", "绝对路径")
			ui.Flow(c).FillWidth().Gap(6).Children(func() {
				if ui.Button(c.Key("refresh"), "获取 / 刷新列表").Disabled(cancel != nil).Clicked() {
					fetch(1)
				}
				if ui.Button(c.Key("prev"), "上一页").Disabled(cancel != nil || page == 1).Clicked() {
					fetch(page - 1)
				}
				if ui.Button(c.Key("next"), "下一页").Disabled(cancel != nil || !next).Clicked() {
					fetch(page + 1)
				}
				if cancel != nil && ui.Button(c.Key("stop"), "取消").Clicked() {
					cancel()
				}
			})
			ui.Wrap(c, status)
			if savedPath != "" && ui.Button(c.Key("reveal"), "定位文件").Clicked() {
				if err := wslRevealFile(savedPath); err != nil {
					status = err.Error()
				}
			}
			if size > 0 {
				n := received.Load()
				ui.Text(c, fmt.Sprintf("%d%% · %.1f / %.1f MiB", 100*n/size, float64(n)/(1<<20), float64(size)/(1<<20)))
			}
		})
		if len(releases) > 0 {
			managementSection(c, fmt.Sprintf("官方发布列表 · 第 %d 页", page), func() {
				for _, r := range releases {
					if r.Draft || !wslReleaseTag.MatchString(r.Tag) {
						continue
					}
					title := r.Tag
					if r.Prerelease {
						title += "（预发布）"
					}
					if ui.Button(c.Key("tag-"+r.Tag), title+" · 发布说明").Clicked() {
						open(wslTagPage(r.Tag))
					}
					found := false
					for _, a := range r.Assets {
						if a.architecture(r.Tag) != arch {
							continue
						}
						found = true
						if a.checksum() == "" {
							ui.Text(c, a.Name+"：无官方 SHA-256，不提供下载")
							continue
						}
						if ui.Button(c.Key(r.Tag+"-"+a.Name), "下载 "+a.Name).Disabled(cancel != nil).Clicked() {
							save(r.Tag, a, dir)
						}
					}
					if !found {
						ui.Text(c, "此版本无 "+arch+" MSI")
					}
				}
			})
		}
	}
}
