package procexec

import (
	"errors"
	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/procinfo"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageIdentityRefusesForeignProcess(t *testing.T) {
	p, err := procinfo.Query(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(p.Path)
	family := "40459File-New-Project.EarTrumpet_725pr5jq8wr8a"
	action := func(windows.Handle) error { t.Fatal("foreign process accepted"); return nil }
	if ok, err := packageProcess(*p, name, family, 0, action); err != nil || ok {
		t.Fatalf("unexpected match %v error %v", ok, err)
	}
	p.StartedAt = p.StartedAt.Add(time.Second)
	if ok, err := packageProcess(*p, name, family, 0, action); ok || !errors.Is(err, ErrPIDRecycled) {
		t.Fatalf("stale target: %v %v", ok, err)
	}
}
