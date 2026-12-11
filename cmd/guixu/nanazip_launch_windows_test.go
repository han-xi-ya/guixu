package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func TestNanaLaunchClick(t *testing.T) {
	for _, mode := range []string{"success", "failure", "changed", "live"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "live" && os.Getenv("GUIXU_TEST_LAUNCH_NANAZIP") != "1" {
				t.Skip("opens the installed NanaZip")
			}
			p := windowsPackages[0]
			inv := new(app.Invalidator)
			calls := 0
			query := func(ctx context.Context, p windowsPackage) (packageSnapshot, error) {
				if mode == "live" {
					return queryWindowsPackage(ctx, p)
				}
				calls++
				if mode == "changed" && calls > 1 {
					return packageSnapshot{}, nil
				}
				return packageSnapshot{Version: "1.0.0.0", Family: p.family, AppID: p.family + "!NanaZip.Modern"}, nil
			}
			launches := make(chan string, 2)
			launch := func(target string) error {
				launches <- target
				if mode == "failure" {
					return errors.New("fixture rejected")
				}
				if mode == "live" {
					return launchPackageInExplorer(target)
				}
				return nil
			}
			pg := ui.NewPage(ui.PageConfig{Invalidator: inv, View: nanaPageWithLauncher(inv, p, query, launch)})
			s, err := headless.Open(ui.Configure(pg, app.Config{Width: 840, Height: 640}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := s.Driver()
			await := func(word string) {
				t.Helper()
				end := time.Now().Add(20 * time.Second)
				for time.Now().Before(end) {
					if err := d.Paint(); err != nil {
						t.Fatal(err)
					}
					for _, l := range d.Snapshot().Labels {
						if strings.Contains(l.Value, word) {
							return
						}
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatal("没有显示", word)
			}
			await("已安装 ·")
			click := func(label string) {
				t.Helper()
				for _, h := range d.Snapshot().Hits {
					if h.Label == label {
						if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatal("没有按钮", label)
			}
			click("启动")
			want := "已向 Windows 提交"
			if mode == "failure" {
				want = "fixture rejected"
			}
			if mode == "changed" {
				want = "应用注册已变化"
			}
			await(want)
			if mode == "changed" {
				if len(launches) != 0 {
					t.Fatal("launched stale entry")
				}
			} else if len(launches) != 1 || <-launches != nanaMainTarget {
				t.Fatal("wrong dispatch")
			}
			click("重新检测")
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
