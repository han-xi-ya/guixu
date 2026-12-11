package main

import (
	"testing"

	"guixu/internal/engine"
)

func TestActionTarget(t *testing.T) {
	a := engine.Instance{PID: 1, PathKnown: true, Ours: true}
	b := engine.Instance{PID: 2, PathKnown: true}
	c := engine.Instance{PID: 3, PathKnown: true}
	for _, tc := range []struct {
		rows     []engine.Instance
		external bool
		want     uint32
	}{
		{nil, true, 0}, {[]engine.Instance{b}, false, 0},
		{[]engine.Instance{b}, true, 2}, {[]engine.Instance{b, c}, true, 0},
		{[]engine.Instance{b, a}, true, 1}, {[]engine.Instance{a, {PID: 4}}, true, 0},
		{[]engine.Instance{a, {PID: 4, PathKnown: true, Ours: true}}, false, 0},
	} {
		got, err := actionTarget(tc.rows, tc.external)
		if got != tc.want || (err != nil) != (tc.want == 0) {
			t.Errorf("instances=%v external=%v: got %d, %v; want %d", tc.rows, tc.external, got, err, tc.want)
		}
	}
}
