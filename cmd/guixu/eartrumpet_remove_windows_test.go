package main

import (
	"context"
	"errors"
	"testing"
)

func TestEarRemove(t *testing.T) {
	p := windowsPackages[1]
	v := "2.3.0.20"
	installed := packageSnapshot{Family: p.family, Version: v, StoreVersion: "1.0.0.0"}
	store := packageSnapshot{StoreVersion: "1.0.0.0"}
	for _, tc := range []struct {
		name                             string
		before, after                    packageSnapshot
		failRemove, failRead, called, ok bool
	}{
		{"coexisting store retained", installed, store, false, false, true, true},
		{"store only", store, store, false, false, false, false},
		{"version changed", packageSnapshot{Family: p.family, Version: "2.3.0.21"}, store, false, false, false, false},
		{"wrong family", packageSnapshot{Family: p.otherFamily, Version: v}, store, false, false, false, false},
		{"command failed", installed, store, true, false, true, false},
		{"still registered", installed, installed, false, false, true, false},
		{"readback failed", installed, store, false, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := earRemove(context.Background(), p, v, func(_ context.Context, got string) error {
				called = true
				if got != v {
					t.Fatal(got)
				}
				if tc.failRemove {
					return errors.New("failed")
				}
				return nil
			}, func(context.Context, windowsPackage) (packageSnapshot, error) {
				if !called {
					return tc.before, nil
				}
				if tc.failRead {
					return packageSnapshot{}, errors.New("read failed")
				}
				return tc.after, nil
			})
			if called != tc.called || (err == nil) != tc.ok {
				t.Fatalf("called=%v err=%v", called, err)
			}
		})
	}
}
