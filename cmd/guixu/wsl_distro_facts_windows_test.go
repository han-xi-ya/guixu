package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDistroNetworkSkipsGuest(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"stopped since refresh", nil},
		{"cannot verify state", errors.New("list failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := distroNetwork(context.Background(), "test", func(context.Context) ([]string, error) {
				return []string{"test-copy"}, tc.err
			}, func(context.Context, string, ...string) (string, error) {
				t.Fatal("guest command must not be invoked")
				return "", nil
			})
			if err == nil {
				t.Fatal("expected refusal")
			}
		})
	}
}

func TestDistroNetworkTargetsRunningGuest(t *testing.T) {
	const name = "test instance"
	t.Setenv("USERPROFILE", t.TempDir()) // no .wslconfig → host mode falls back to nat
	out, err := distroNetwork(context.Background(), name, func(context.Context) ([]string, error) {
		return []string{"another", name}, nil
	}, func(_ context.Context, exe string, args ...string) (string, error) {
		if exe != "wsl.exe" || len(args) < 4 || !slices.Equal(args[:3], []string{"--distribution", name, "--exec"}) {
			t.Fatalf("wrong guest invocation: %s %q", exe, args)
		}
		return "ip\t192.0.2.1 192.0.2.2\nmode\tmirrored\n", nil
	})
	if err != nil || !strings.Contains(out, "IP：192.0.2.1") || !strings.Contains(out, "网络模式：mirrored") || !strings.Contains(out, "宿主 .wslconfig 模式：nat") {
		t.Fatalf("network details: %q, %v", out, err)
	}
}

func TestWslNetworkIPv4Fallback(t *testing.T) {
	const name = "test instance"
	t.Setenv("USERPROFILE", t.TempDir())
	calls := 0
	out, err := distroNetwork(context.Background(), name, func(context.Context) ([]string, error) {
		return []string{name}, nil
	}, func(_ context.Context, _ string, args ...string) (string, error) {
		calls++
		if calls == 1 {
			return "ip\t\nmode\t不可用\n", nil // hostname -I 无输出
		}
		if !slices.Equal(args, []string{"--distribution", name, "--exec", "ip", "-4", "-o", "addr", "show", "scope", "global"}) {
			t.Fatalf("fallback invocation: %q", args)
		}
		return "3: eth0    inet 172.25.1.7/24 brd 172.25.1.255 scope global eth0\\       valid_lft forever\n", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !strings.Contains(out, "IP：172.25.1.7") {
		t.Fatalf("expected fallback hit, got calls=%d out=%q", calls, out)
	}
	// Both channels empty: the gap is reported instead of being folded into success.
	out, err = distroNetwork(context.Background(), name, func(context.Context) ([]string, error) {
		return []string{name}, nil
	}, func(context.Context, string, ...string) (string, error) {
		return "", nil
	})
	if err != nil || !strings.Contains(out, "不可用") || !strings.Contains(out, "未取到发行版 IPv4") {
		t.Fatalf("missing IP must be reported: %q, %v", out, err)
	}
}

func TestWslNetworkingModeParse(t *testing.T) {
	for _, tc := range []struct {
		text   string
		want   string
		wantOK bool
	}{
		{"[networking]\nnetworkingMode=Mirrored\n", "mirrored", true},
		{"[wsl2]\nnetworkingMode=nat  # comment\n", "nat", true},
		{"[wsl2]\nnetworkingMode=bridged\n[networking]\nnetworkingMode=mirrored\n", "mirrored", true},
		{"[networking]\nnetworkingMode=gone\n", "gone", true},
		{"[wsl2]\nprocessors=4\n", "", false},
		{"[networking]\nnetworkingMode=\n", "", true},
	} {
		v, ok := wslconfigNetworkingMode(tc.text)
		if v != tc.want || ok != tc.wantOK {
			t.Errorf("parse %q = (%q,%v), want (%q,%v)", tc.text, v, ok, tc.want, tc.wantOK)
		}
	}
}

func TestWslHostNetworkModeFixture(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	if got := hostNetworkMode(); got != "nat" {
		t.Fatalf("absent file: %q, want nat", got)
	}
	os.WriteFile(filepath.Join(home, ".wslconfig"), []byte("[networking]\nnetworkingMode=weird\n"), 0o600)
	if got := hostNetworkMode(); got != "unknown" {
		t.Fatalf("invalid value must not fold into nat: %q", got)
	}
	os.WriteFile(filepath.Join(home, ".wslconfig"), []byte("[networking]\nnetworkingMode=mirrored\n"), 0o600)
	out, err := distroNetwork(context.Background(), "d", func(context.Context) ([]string, error) {
		return []string{"d"}, nil
	}, func(context.Context, string, ...string) (string, error) {
		return "ip\t192.0.2.9\nmode\tmirrored\n", nil
	})
	if err != nil || !strings.Contains(out, "本机为镜像网络") || !strings.Contains(out, "宿主 .wslconfig 模式：mirrored") {
		t.Fatalf("mirrored note: %q, %v", out, err)
	}
}

func TestDistroHostDiskSparseFixture(t *testing.T) {
	fact := distroFact{base: t.TempDir(), generation: "WSL 2", vhdName: "custom.vhdx"}
	if _, err := distroHostDisk(fact); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing VHDX: %v", err)
	}
	f, err := os.Create(filepath.Join(fact.base, fact.vhdName))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var returned uint32
	if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &returned, nil); err != nil {
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			t.Skipf("temporary volume lacks sparse file support: %v", err)
		}
		t.Fatal(err)
	}
	const size = 16 << 20
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	out, err := distroHostDisk(fact)
	if err != nil || !strings.Contains(out, fmt.Sprintf("VHDX 文件逻辑长度：%d 字节\n宿主文件占用：0 字节", size)) {
		t.Fatalf("empty sparse file: %q, %v", out, err)
	}
}

func TestDistroGuestDiskFixture(t *testing.T) {
	const name = "fixture distro"
	for _, tc := range []struct {
		name             string
		names            []string
		listErr, runErr  error
		output           string
		wantCall, wantOK bool
	}{
		{name: "stopped", names: []string{name + "-copy"}},
		{name: "unknown", names: []string{name}, listErr: errors.New("list denied")},
		{name: "df failed", names: []string{name}, wantCall: true, runErr: errors.New("df missing")},
		{name: "bad output", names: []string{name}, wantCall: true, output: "incomplete"},
		{name: "running", names: []string{name}, wantCall: true, wantOK: true, output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sdc 1000 300 650 32% /\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			out, err := distroGuestDisk(context.Background(), name, func(context.Context) ([]string, error) {
				return tc.names, tc.listErr
			}, func(_ context.Context, exe string, args ...string) (string, error) {
				called = true
				if exe != "wsl.exe" || !slices.Equal(args, []string{"--distribution", name, "--exec", "df", "-Pk", "/"}) {
					t.Fatalf("wrong guest: %s %q", exe, args)
				}
				return tc.output, tc.runErr
			})
			if called != tc.wantCall || (err == nil) != tc.wantOK || tc.wantOK && !strings.Contains(out, "总量：1000 · 已用：300 · 可用：650") {
				t.Fatalf("called=%v, output=%q, err=%v", called, out, err)
			}
		})
	}
}
