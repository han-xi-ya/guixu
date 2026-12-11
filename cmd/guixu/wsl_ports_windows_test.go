package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
)

func TestWslPortSystemRows(t *testing.T) {
	raw := "侦听 ipv4:                 连接到 ipv4:\r\n地址            端口        地址            端口\r\n-----------\r\n0.0.0.0 8000 172.28.1.2 80\r\n::1 9000 ::1 80\r\n127.0.0.1 65536 127.0.0.1 80\r\n"
	want := []string{"0.0.0.0:8000 → 172.28.1.2:80", "[::1]:9000 → [::1]:80"}
	if got := wslSystemPortRows(raw); !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestWslPortNumber(t *testing.T) {
	for _, s := range []string{"0", "-1", "65536", "*", "127.0.0.1:123", "80,bind=0.0.0.0"} {
		if _, err := wslPortNumber(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if n, err := wslPortNumber(" 65535 "); err != nil || n != 65535 {
		t.Fatal(n, err)
	}
}

// No sockets or WSL processes: Accept blocks until the fixture is closed.
type wslFixtureListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *wslFixtureListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *wslFixtureListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *wslFixtureListener) Addr() net.Addr { return nil }

func TestWslPortEdit(t *testing.T) {
	for _, scenario := range []string{"target unavailable", "bind conflict", "cancel after bind", "same port", "new port"} {
		t.Run(scenario, func(t *testing.T) {
			before := wslPortSpec{"old", 18080, 80}
			next := wslPortSpec{"new", 18081, 81}
			if scenario == "same port" {
				next.host = before.host
			}
			original := &wslFixtureListener{closed: make(chan struct{})}
			old := &wslPortRule{listener: original, cancel: func() {}}
			old.spec.Store(&before)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reserved := &wslFixtureListener{closed: make(chan struct{})}
			failure := errors.New(scenario)
			ln, err := wslPortPrepare(ctx, old, next, func(_ context.Context, target wslPortSpec) error {
				if target != next {
					t.Fatalf("probed %v, want %v", target, next)
				}
				if scenario == "target unavailable" {
					return failure
				}
				return nil
			}, func(network, addr string) (net.Listener, error) {
				if network != "tcp4" || addr != "127.0.0.1:18081" || scenario == "target unavailable" {
					t.Fatalf("unexpected bind: %s %s", network, addr)
				}
				if scenario == "bind conflict" {
					return nil, failure
				}
				return reserved, nil
			})
			if scenario == "cancel after bind" {
				cancel()
				failure = context.Canceled
			}
			rule, err := wslPortFinish(ctx, old, next, ln, err)
			switch scenario {
			case "same port", "new port":
				if err != nil || *rule.spec.Load() != next {
					t.Fatalf("edit did not activate %v: %v", next, err)
				}
				if scenario == "new port" {
					defer rule.stop()
					if rule.listener != reserved {
						t.Fatal("new port did not use reserved listener")
					}
					select {
					case <-original.closed:
					default:
						t.Fatal("old port still open")
					}
					return
				}
			default:
				if !errors.Is(err, failure) || *old.spec.Load() != before {
					t.Fatalf("rollback failed: target=%v err=%v", old.spec.Load(), err)
				}
				if scenario == "cancel after bind" {
					select {
					case <-reserved.closed:
					default:
						t.Fatal("cancel left candidate port reserved")
					}
				}
			}
			if rule != old || rule.listener != original {
				t.Fatal("old listener replaced")
			}
			select {
			case <-original.closed:
				t.Fatal("old listener closed")
			default:
			}
		})
	}
}
