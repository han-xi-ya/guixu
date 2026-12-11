package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	workbench "guixu/internal/ui"
)

// This test is also the child executable. It owns its own listener and exits
// only after the same stdin command the console sends to Piik.
func TestPiikLifecycleChild(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--piik-test-port" {
		t.Skip("subprocess only")
	}
	n, err := strconv.ParseUint(os.Args[len(os.Args)-1], 10, 16)
	if err != nil || n == 0 {
		t.Fatal("invalid helper port")
	}
	l, err := net.Listen("tcp4", piikAddress(uint16(n)))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "ready")
	}))
	if line, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("unexpected stop command: %q (%v)", line, err)
	}
	fmt.Println("received stop command")
}

func TestPiikConsoleLifecycle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	if dataroot.Root() != filepath.Join(root, "guixu") {
		t.Skip("active data root is not isolated")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer external.Close()
	externalPort := uint16(external.Listener.Addr().(*net.TCPAddr).Port)

	reservation, err := net.Listen("tcp4", piikAddress(0))
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(reservation.Addr().(*net.TCPAddr).Port)
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithCancel(context.Background())
	defer cancel()
	inv := new(app.Invalidator)
	children := make(chan *piikChild, 1)
	portText := strconv.Itoa(int(port))
	var childOutput bytes.Buffer
	opened := make(chan string, 1)
	view := piikConsoleWith(life, inv, portText, func(ctx context.Context, n uint16) (*piikChild, error) {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPiikLifecycleChild$", "--", "--piik-test-port", strconv.Itoa(int(n)))
		cmd.Stderr = os.Stderr
		cmd.Stdout = &childOutput
		p, err := startPiikChild(cmd, n)
		if err == nil {
			children <- p
		}
		return p, err
	}, func(u string) error { opened <- u; return nil })
	model := workbench.NewModel()
	if !model.Select("piik") {
		t.Fatal("Piik missing from hosted applications")
	}
	model.SetApplicationConsole("piik", view)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: model.Hosted})
	s, err := headless.Open(ui.Configure(page, app.Config{Width: 960, Height: 720}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	click := func(label string) {
		t.Helper()
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		for _, h := range d.Snapshot().Hits {
			if h.Label == label {
				if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("button not found: %s", label)
	}
	expect := func(label string) {
		t.Helper()
		if err := s.Expect("text", label, "within", "5000"); err != nil {
			t.Fatal(err)
		}
	}

	click("启动本机服务")
	ready := "本机服务已就绪：http://" + piikAddress(port)
	expect(ready)
	select {
	case u := <-opened:
		if want := "http://" + piikAddress(port) + "/"; u != want {
			t.Fatalf("GUI 就绪后自动打开的地址 %q，应为 %q", u, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("GUI 就绪后没有自动打开管理页")
	}
	var child *piikChild
	select {
	case child = <-children:
	case <-time.After(time.Second):
		t.Fatal("no child for ready console")
	}
	click("版本管理")
	expect("尚未安装。安装命令：guixu install piik")
	if !piikProbe(life, port, child.pid) {
		t.Fatal("child stopped serving while console was hidden")
	}
	click("控制台")
	expect(ready)
	click("停止本次启动的服务")
	expect("服务进程已退出")
	select {
	case <-child.exited:
	default:
		t.Fatal("stop reported before process exit")
	}
	if !bytes.Contains(childOutput.Bytes(), []byte("received stop command")) {
		t.Fatalf("child did not acknowledge graceful stop: %s", childOutput.String())
	}
	if err := piikAvailable(port); err != nil {
		t.Fatalf("child port still occupied: %v", err)
	}
	if !piikProbe(life, externalPort, uint32(os.Getpid())) {
		t.Fatal("unrelated HTTP service no longer reachable")
	}
}
