package main

import (
	"slices"
	"testing"

	"guixu/internal/ui"
)

func TestLocalVersionOrder(t *testing.T) {
	rows := []ui.LocalVersionRow{{Version: "4.9", Selected: true}, {Version: "custom"}, {Version: "4.10-rc.1"}, {Version: "4.10"}}
	slices.SortFunc(rows, compareLocalRows)
	for i, want := range []string{"4.10", "4.10-rc.1", "4.9", "custom"} {
		if rows[i].Version != want {
			t.Fatalf("第 %d 个版本 = %q，期望 %q", i+1, rows[i].Version, want)
		}
	}
}
