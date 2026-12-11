package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
)

func TestWslLoopbackTransactionalEdit(t *testing.T) {
	sock := func() net.Listener {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	oldSock, occupied := sock(), sock()
	defer oldSock.Close()
	defer occupied.Close()
	original := wslPortSpec{host: uint16(oldSock.Addr().(*net.TCPAddr).Port), guest: 4040, distro: "Fixture"}
	old := &wslPortRule{listener: oldSock}
	old.spec.Store(&original)
	for _, mode := range []string{"conflict", "cancel", "offline"} {
		t.Run(mode, func(t *testing.T) {
			next := original
			next.host = uint16(occupied.Addr().(*net.TCPAddr).Port)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			ln, err := wslPortPrepare(ctx, old, next, func(context.Context, wslPortSpec) error {
				switch mode {
				case "offline":
					return errors.New("offline")
				case "cancel":
					stop()
				}
				return nil
			}, net.Listen)
			if err == nil || ln != nil || *old.spec.Load() != original {
				t.Fatal("edit unexpectedly replaced existing rule", err)
			}
			c, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", original.host))
			if err != nil {
				t.Fatal("original port closed", err)
			}
			c.Close()
		})
	}
	next := original
	next.guest = 5050
	ln, err := wslPortPrepare(context.Background(), old, next, func(context.Context, wslPortSpec) error { return nil }, net.Listen)
	if err != nil || ln != nil {
		t.Fatal("same-port edit attempted rebind", err)
	}
	if got := wslPortApply(old, next, ln); got != old || *got.spec.Load() != next || got.listener != oldSock {
		t.Fatal("did not retain listener")
	}
}
