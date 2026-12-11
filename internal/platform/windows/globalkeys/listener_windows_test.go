package globalkeys

import (
	"errors"
	"slices"
	"testing"

	"guixu/internal/hotkey"
)

func TestAcquireRollback(t *testing.T) {
	conflict := errors.New("already registered")
	var removed []int
	_, err := acquire(make([]hotkey.Binding, 4), func(id int, _ hotkey.Combo) error {
		if id == 3 {
			return conflict
		}
		if id > 3 {
			t.Fatal("registered after failure")
		}
		return nil
	}, func(id int) { removed = append(removed, id) })
	if !errors.Is(err, conflict) || !slices.Equal(removed, []int{2, 1}) {
		t.Fatalf("partial registration not rolled back: %v, %v", removed, err)
	}
}
