package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	vivaui "github.com/vivaui/viva/ui"
)

func TestLanNetworkWideFrames(t *testing.T) {
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		t.Skip("no frame dir")
	}
	wait := func(d *vivaapp.Driver, want string) {
		t.Helper()
		for range 300 {
			if err := d.Paint(); err != nil {
				t.Fatal(err)
			}
			f := d.Snapshot()
			for _, l := range f.Labels {
				if l.Value == want {
					return
				}
			}
			for _, h := range f.Hits {
				if h.Label == want {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("缺少 %s", want)
	}
	inv := new(vivaapp.Invalidator)
	probe := func(_ lanLink, ip netip.Addr) lanResult {
		r := lanResult{ip: ip}
		if ip.String() == "192.168.50.1" {
			r.mac, r.elapsed = "02:00:00:00:00:01", 24*time.Millisecond
		}
		return r
	}
	s, err := headless.Open(vivaui.Configure(vivaui.NewPage(vivaui.PageConfig{Invalidator: inv, View: lanProbeView(inv, fixtureLANLinks, probe)}), vivaapp.Config{Width: 1080, Height: 720}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wait(s.Driver(), "开始发现")
	for _, h := range s.Driver().Snapshot().Hits {
		if h.Label == "开始发现" {
			if err := s.Driver().Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	wait(s.Driver(), "02:00:00:00:00:01")
	wait(s.Driver(), "24 ms")
	if err := s.Screenshot(filepath.Join(dir, "lan-wide.png")); err != nil {
		t.Fatal(err)
	}
	s.Close()

	inv2 := new(vivaapp.Invalidator)
	s2, err := headless.Open(vivaui.Configure(vivaui.NewPage(vivaui.PageConfig{Invalidator: inv2, View: newNetworkView(inv2)}), vivaapp.Config{Width: 1080, Height: 720}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := s2.Driver()
	wait(d, "测试连通性")
	for _, h := range d.Snapshot().Hits {
		if h.Label == "测试连通性" {
			if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	for range 300 {
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		done := false
		for _, l := range d.Snapshot().Labels {
			if l.Value == "失败" || l.Value == "成功" {
				done = true
			}
		}
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s2.Screenshot(filepath.Join(dir, "net-wide.png")); err != nil {
		t.Fatal(err)
	}
	s2.Close()
}
