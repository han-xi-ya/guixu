package main

import (
	"context"
	"strings"
	"testing"
)

func TestEarLaunchChannelRecheck(t *testing.T) {
	p := windowsPackages[1]
	for _, tc := range []struct {
		name, family, entry string
		want                bool
	}{
		{"direct", p.family, "EarTrumpet", true}, {"store", p.otherFamily, "EarTrumpet", false}, {"changed entry", p.family, "Other", false}, {"removed", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			msg, err := dispatchPackage(context.Background(), p, earMainTarget, func(context.Context, windowsPackage) (packageSnapshot, error) {
				return packageSnapshot{Family: tc.family, Version: "2.3.0.20", AppID: tc.family + "!" + tc.entry}, nil
			}, func(target string) error {
				called = true
				if target != earMainTarget {
					t.Fatal(target)
				}
				return nil
			})
			if called != tc.want || (err == nil) != tc.want || (called && !strings.Contains(msg, "提交")) {
				t.Fatal(called, msg, err)
			}
		})
	}
}
