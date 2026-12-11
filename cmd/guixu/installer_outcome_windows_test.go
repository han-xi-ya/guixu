package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type wizardTestExit int

func (e wizardTestExit) ExitCode() int { return int(e) }
func (e wizardTestExit) Error() string { return "wizard exit" }

func TestInstallerWizardOutcomes(t *testing.T) {
	fail := errors.New("test failure")
	for _, tc := range []struct {
		name                           string
		verify, start, wait, installed error
		want                           string
	}{
		{"digest mismatch", fail, nil, nil, nil, "安装失败"},
		{"cannot start", nil, fail, nil, nil, "安装失败"},
		{"user cancelled", nil, nil, wizardTestExit(1), nil, "安装已取消"},
		{"wizard failed", nil, nil, wizardTestExit(2), nil, "安装失败"},
		{"old version remains", nil, nil, nil, fail, "安装复核失败"},
		{"target installed", nil, nil, nil, nil, "安装已完成"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var started, rechecked bool
			var result string
			monitorInstaller(func(_ context.Context, launch func(string) error) error {
				if tc.verify != nil {
					return tc.verify
				}
				return launch("fixture")
			}, func(string) (func() error, error) {
				if tc.verify != nil {
					t.Fatal("unverified launch")
				}
				return func() error {
					if !started {
						t.Fatal("wait before start notification")
					}
					return tc.wait
				}, tc.start
			}, func() error {
				rechecked = true
				return tc.installed
			}, func(note string, final bool) {
				if final {
					result = note
				} else {
					started = true
				}
			})
			if started != (tc.verify == nil && tc.start == nil) || rechecked != (started && tc.wait == nil) || !strings.HasPrefix(result, tc.want) {
				t.Fatalf("started=%t rechecked=%t result=%q", started, rechecked, result)
			}
		})
	}
}
