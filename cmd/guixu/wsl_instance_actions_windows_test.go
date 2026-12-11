package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestInstanceWindowDispatch(t *testing.T) {
	for _, tc := range []struct {
		op, name, base string
		allow          bool
	}{
		{"打开终端", "Debian", "registered", true},
		{"打开文件夹", "Debian", "registered", true},
		{"打开终端", "Debian", "stale", false},
		{"打开文件夹", `Debian\share`, "registered", false},
		{"打开终端", "--exec", "registered", false},
		{"未知", "Debian", "registered", false},
	} {
		launched := false
		_, err := performInstanceAction(context.Background(), tc.op, tc.name, tc.base, func() (map[string]string, error) {
			return map[string]string{tc.name: "registered"}, nil
		}, func(op, name string) error {
			launched = op == tc.op && name == tc.name
			return nil
		}, nil)
		if launched != tc.allow || (err == nil) != tc.allow {
			t.Fatalf("%+v: launched=%v err=%v", tc, launched, err)
		}
	}
}

func TestInstanceRestartStages(t *testing.T) {
	want := [][]string{
		{"wsl.exe", "--terminate", "Debian"},
		{"wsl.exe", "--distribution", "Debian", "--exec", "/bin/sh", "-c", "nohup sleep infinity </dev/null >/dev/null 2>&1 &"},
		{"wsl.exe", "--distribution", "Debian", "--exec", "/bin/true"},
	}
	for _, tc := range []struct{ changeAt, failAt, calls int }{
		{0, 0, 3}, {1, 0, 0}, {2, 0, 1}, {3, 0, 2},
		{0, 1, 1}, {0, 2, 2}, {0, 3, 3},
	} {
		checks := 0
		var got [][]string
		_, err := performInstanceAction(context.Background(), "重启", "Debian", "original", func() (map[string]string, error) {
			checks++
			if checks == tc.changeAt {
				return map[string]string{"Debian": "replacement"}, nil
			}
			return map[string]string{"Debian": "original"}, nil
		}, nil, func(_ context.Context, exe string, args ...string) (string, error) {
			got = append(got, append([]string{exe}, args...))
			if len(got) == tc.failAt {
				return "", errors.New("command failed")
			}
			return "", nil
		})
		if (err == nil) != (tc.changeAt == 0 && tc.failAt == 0) || len(got) != tc.calls || (tc.calls > 0 && !reflect.DeepEqual(got, want[:tc.calls])) {
			t.Fatalf("%+v: commands=%q err=%v", tc, got, err)
		}
	}
}
