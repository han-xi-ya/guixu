package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procguard"
)

func TestPortReleaseWideFrame(t *testing.T) {
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		t.Skip("no frame dir")
	}
	// FILETIME = 100ns ticks since 1601; identity carries the packed value.
	created := uint64(time.Date(2025, 10, 18, 9, 42, 0, 0, time.Local).UnixNano() + 116444736000000000)
	query := func(uint16) ([]releaseRow, error) {
		return []releaseRow{
			{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:8080"), pid: 6128, state: 2}, id: procguard.Identity{Path: `C:\Demo\server.exe`, Created: created}},
			{releaseEndpoint: releaseEndpoint{protocol: "UDP", local: netip.MustParseAddrPort("[::]:5353"), pid: 1040}, denied: "无法读取进程身份"},
		}, nil
	}
	for _, frame := range []struct {
		name  string
		width int
	}{{"wide", 1080}, {"narrow", 520}} {
		t.Run(frame.name, func(t *testing.T) {
			inv := new(app.Invalidator)
			p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: portReleaseView(inv, query, nil)})
			s, err := headless.Open(ui.Configure(p, app.Config{Width: frame.width, Height: 720}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := s.Driver()
			for range 300 {
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				for _, l := range d.Snapshot().Labels {
					if l.Value == "只读" {
						if err := s.Screenshot(filepath.Join(dir, "portkill-"+frame.name+".png")); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("示例监听列表未显示")
		})
	}
}
