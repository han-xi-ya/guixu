package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	workbench "guixu/internal/ui"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPiikLoopback(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ready")) }))
	defer s.Close()
	port := uint16(s.Listener.Addr().(*net.TCPAddr).Port)
	if err := piikAvailable(port); err == nil {
		t.Fatal("occupied port accepted")
	}
	pid := uint32(os.Getpid())
	if piikProbe(context.Background(), port, pid+1) {
		t.Fatal("foreign listener accepted")
	}
	done := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := piikWait(ctx, done, func(ctx context.Context) bool { return piikProbe(ctx, port, pid) }); err != nil {
		t.Fatal(err)
	}
	close(done)
	if err := piikWait(ctx, done, func(context.Context) bool { return true }); err == nil {
		t.Fatal("early exit reported ready")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel2()
	if err := piikWait(ctx2, make(chan struct{}), func(context.Context) bool { return false }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
func TestPiikConsoleInitialState(t *testing.T) {
	inv := new(app.Invalidator)
	v := piikConsole(context.Background(), inv)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) { ui.Column(c).Fill().Children(func() { v(c) }) }})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 640, Height: 500}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if err = d.Paint(); err != nil {
		t.Fatal(err)
	}
	for _, l := range d.Snapshot().Labels {
		if l.Value == "尚未启动" {
			return
		}
	}
	t.Fatal("missing idle state")
}

func TestPiikReviewFrames(t *testing.T) {
	dir := os.Getenv("GUIXU_FRAME_DIR")
	if dir == "" {
		t.Skip("set GUIXU_FRAME_DIR to export review frames")
	}
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	for _, width := range []int{1080, 640} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			shell, model := workbench.NewShell(), workbench.NewModel()
			model.Select("piik")
			shell.Select("piik", workbench.PageHosted)
			inv := new(app.Invalidator)
			model.SetApplicationConsole("piik", piikConsole(context.Background(), inv))
			shell.SetThemeChoice(workbench.ThemeLight)
			palette := shell.Palette()
			page := ui.NewPage(ui.PageConfig{Theme: &palette, Invalidator: inv, View: func(c ui.C) { shell.Page(c, model.Hosted) }})
			s, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: 720}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.Expect("text", "尚未启动", "within", "5000"); err != nil {
				t.Fatal(err)
			}
			if err := s.Screenshot(filepath.Join(dir, fmt.Sprintf("piik-console-%d.png", width))); err != nil {
				t.Fatal(err)
			}
		})
	}
}
