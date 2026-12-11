package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"guixu/internal/ledger"
)

func TestPiikForegroundCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	p := &piikChild{pid: 41, port: 8787, input: writer, exited: make(chan struct{})}
	root := t.TempDir()
	launch := func(life context.Context, port uint16, gotRoot, version string) (*piikChild, error) {
		if port != p.port || gotRoot != root || version != "v2" {
			return nil, errors.New("launch received unexpected port, root or version")
		}
		go func() { <-life.Done(); close(p.exited) }()
		return p, nil
	}
	probe := func(_ context.Context, port uint16, pid uint32) bool {
		return port == p.port && pid == p.pid
	}
	r, w := io.Pipe()
	defer r.Close()
	opened := make(chan string, 1)
	result := make(chan error, 1)
	go func() {
		result <- piikForeground(ctx, root, "v2", w, launch, probe, func(u string) error { opened <- u; return nil })
		w.Close()
	}()
	var msg [256]byte
	n, err := r.Read(msg[:])
	if err != nil || !strings.Contains(string(msg[:n]), "127.0.0.1:8787") {
		t.Fatalf("readiness: %q, %v", msg[:n], err)
	}
	select {
	case u := <-opened:
		if want := "http://127.0.0.1:8787/"; u != want {
			t.Fatalf("就绪后自动打开的地址 %q，应为 %q", u, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("就绪后没有自动打开管理页")
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	select {
	case <-p.exited:
	default:
		t.Fatal("returned before child exited")
	}
}

func TestPiikForegroundStartupFailure(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	p := &piikChild{input: writer, exited: make(chan struct{})}
	close(p.exited)
	var out bytes.Buffer
	err := piikForeground(context.Background(), t.TempDir(), "", &out,
		func(context.Context, uint16, string, string) (*piikChild, error) { return p, nil },
		func(context.Context, uint16, uint32) bool { t.Fatal("probed exited child"); return false },
		func(string) error { t.Fatal("秒退的服务不该被自动打开"); return nil })
	if err == nil || out.Len() != 0 {
		t.Fatalf("early exit: output=%q err=%v", out.String(), err)
	}
}

func TestPiikStopRejectsUnownedProcess(t *testing.T) {
	for _, args := range [][]string{{"piik"}, {"piik", "--force"}} {
		err := runStop(append(args, "--root", t.TempDir()))
		if err == nil || !strings.Contains(err.Error(), "Ctrl+C") {
			t.Fatalf("stop %v: %v", args, err)
		}
	}
}

func TestPiikCLIRejectsInactiveVersion(t *testing.T) {
	root := t.TempDir()
	b := ledger.NewOwnLedger(root)
	b.Entry("piik").ActiveVersion = "2"
	if err := b.Write(root); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(l.Addr().(*net.TCPAddr).Port)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := piikLaunchAt(context.Background(), port, root, "v1")
	if p != nil || err == nil || !strings.Contains(err.Error(), "不是当前生效版本") {
		t.Fatalf("inactive version: child=%v err=%v", p, err)
	}
}
