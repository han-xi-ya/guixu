package engine

import (
	"context"
	"errors"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"os"
	"testing"
)

func TestInstallCancelDoesNotPublishAndCanRetry(t *testing.T) {
	s := airsnipSpec(t)
	body := portableZip(t, map[string]string{"airsnip.exe": "test payload"})
	h := testHost(t, newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", body)))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.DownloadContext = ctx
	h.OnDownload = func(n, total int64) {
		if n > 0 {
			cancel()
		}
	}
	if _, err := h.Install(s, "1.1.2", false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(dataroot.VersionDirIn(h.OwnRoot, s.ID, "1.1.2")); !os.IsNotExist(err) {
		t.Fatal("cancelled install published directory", err)
	}
	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil || book.Entries[s.ID] != nil {
		t.Fatal("cancelled install created receipt", err)
	}
	h.DownloadContext = nil
	h.OnDownload = nil
	plan, err := h.Install(s, "1.1.2", false)
	if err != nil || !plan.Done {
		t.Fatal("retry failed", err)
	}
}
