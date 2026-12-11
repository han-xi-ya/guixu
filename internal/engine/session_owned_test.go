package engine

import (
	"errors"
	"guixu/internal/spec"
	"os"
	"testing"
)

// A process matching the active executable is not proof this session owns its stdin.
func TestSessionOwnedRejectsGenericProcessControl(t *testing.T) {
	s, ok := spec.Get("piik")
	if !ok {
		t.Fatal("missing Piik")
	}
	p := LocalProcess{OwnRoot: t.TempDir()}
	if err := p.launchVersion(s, "missing.exe"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("generic launcher reached executable: %v", err)
	}
	if err := p.ControlCurrent(s.ID, "1.0", &HostedInstance{}, true); err == nil {
		t.Fatal("generic force stop accepted")
	}
}
