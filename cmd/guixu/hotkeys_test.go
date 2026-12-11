package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/hotkey"
	"guixu/internal/spec"
)

func TestConfiguredBindings(t *testing.T) {
	root := t.TempDir()
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "hotkeys.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, data := range []string{"", "[]"} {
		if data != "" {
			write(data)
		}
		if bs, err := configuredBindings(root, nil); err != nil || len(bs) != 0 {
			t.Fatalf("default bindings: %v, %v", bs, err)
		}
	}
	for _, s := range spec.All() {
		if len(s.Actions) == 0 {
			continue
		}
		verb := s.Actions[0].Verb
		entry := func(combo, verb string) string {
			return fmt.Sprintf(`{"combo":%q,"softwareID":%q,"verb":%q}`, combo, s.ID, verb)
		}
		e := entry("Ctrl+Shift+K", verb)
		write("[" + e + "]")
		var gotID, gotVerb string
		bs, err := configuredBindings(root, func(id, v string) (bool, string) {
			gotID, gotVerb = id, v
			return true, ""
		})
		if err != nil || len(bs) != 1 {
			t.Fatalf("bindings: %v, %v", bs, err)
		}
		bs[0].Action()
		if gotID != s.ID || gotVerb != verb {
			t.Fatalf("wrong action: %s/%s", gotID, gotVerb)
		}
		write("[" + e + "," + entry("shift+control+k", verb) + "]")
		if _, err := configuredBindings(root, nil); !errors.Is(err, hotkey.ErrConflict) {
			t.Fatalf("expected normalized conflict, got %v", err)
		}
		for _, bad := range []string{"null", "[] {}", "[{}]", "[" + entry("Ctrl+K", "not-declared") + "]"} {
			write(bad)
			if _, err := configuredBindings(root, nil); err == nil {
				t.Fatalf("accepted %s", bad)
			}
		}
		return
	}
	t.Fatal("catalog has no declared action")
}
