package main

import (
	"context"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"net/url"
	"testing"
	"time"
)

func TestProxyRepeatFrame(t *testing.T) {
	for _, w := range []int{400, 960} {
		inv := new(app.Invalidator)
		used := make(chan string, 1)
		view := networkView(inv, func(_ context.Context, u *url.URL, _ bool, _ []string) probeOutcome {
			p, _ := u.User.Password()
			used <- p
			return probeOutcome{target: u.Host, status: "成功：出口 8.8.8.8", elapsed: "24ms", readings: []egressReading{{"first.example", "8.8.8.8", true, 24 * time.Millisecond}, {"second.example", "HTTP 503", false, 12 * time.Millisecond}}}
		})
		s, e := headless.Open(ui.Configure(ui.NewPage(ui.PageConfig{Invalidator: inv, View: view}), app.Config{Width: w, Height: 1100}), nil, headless.Options{})
		if e != nil {
			t.Fatal(e)
		}
		d := s.Driver()
		paint := func() {
			if e := d.Paint(); e != nil {
				t.Fatal(e)
			}
		}
		click := func(label string) {
			t.Helper()
			paint()
			for _, h := range d.Snapshot().Hits {
				if h.Label == label {
					if e := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); e != nil {
						t.Fatal(e)
					}
					paint()
					return
				}
			}
			t.Fatalf("missing %q", label)
		}
		click("代理连通性")
		click("需要账号密码")
		click("密码")
		if e := d.Type("fixture-only"); e != nil {
			t.Fatal(e)
		}
		paint()
		for range 2 {
			click("测试连通性")
			select {
			case p := <-used:
				if p != "fixture-only" {
					t.Fatal("password did not survive retest")
				}
			case <-time.After(time.Second):
				t.Fatal("probe not started")
			}
			deadline := time.Now().Add(time.Second)
			for {
				paint()
				ready := false
				for _, l := range d.Snapshot().Labels {
					if l.Value == "HTTP 503" {
						ready = true
					}
				}
				if ready {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("missing source error in result")
				}
			}
		}
		s.Close()
	}
}
