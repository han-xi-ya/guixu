package main

import "testing"

func TestWSLSystemMutationRejectsOverlap(t *testing.T) {
	_, err := guardWSLSystemChange(func() (string, error) {
		_, nested := guardWSLSystemChange(func() (string, error) { t.Fatal("overlap entered"); return "", nil })
		return "", nested
	})
	if err == nil {
		t.Fatal("missing busy error")
	}
	if _, err := guardWSLSystemChange(func() (string, error) { return "", nil }); err != nil {
		t.Fatal(err)
	}
}
