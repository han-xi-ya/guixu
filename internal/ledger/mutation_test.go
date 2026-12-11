package ledger

import (
	"errors"
	"testing"

	"guixu/internal/platform/windows/filelock"
)

func TestOwnWriteExcludesAnotherWriter(t *testing.T) {
	root := t.TempDir()
	err := WithOwnWrite(root, func(book *OwnLedger) error {
		book.RecordTakeover("tool", "1.0.0", TakeoverRecord{Kind: KindAdopt})
		if err := book.Write(root); err != nil {
			return err
		}
		if err := SetOwnActive(root, "tool", "1.0.0", "busy"); !errors.Is(err, filelock.ErrHeld) {
			t.Fatalf("second writer did not refuse busy root: %v", err)
		}
		onDisk, err := ReadOwnLedger(root)
		if err != nil {
			return err
		}
		if got := onDisk.Entries["tool"].ActiveVersion; got != "" {
			t.Fatalf("busy writer changed active version to %q", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := SetOwnActive(root, "tool", "1.0.0", "retry"); err != nil {
		t.Fatal(err)
	}
	book, err := ReadOwnLedger(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Entries["tool"].ActiveVersion; got != "1.0.0" {
		t.Fatalf("after unlock active version = %q", got)
	}
}
