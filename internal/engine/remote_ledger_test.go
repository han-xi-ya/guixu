package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestListRemoteLedgerState(t *testing.T) {
	s, _ := spec.Get("airsnip")
	upstream := newUpstream(t, oneRelease("v1.1.2", "airsnip-v1.1.2-win-x64.zip", []byte("asset")))

	t.Run("坏账不返回安装状态", func(t *testing.T) {
		h := &Host{OwnRoot: t.TempDir(), Art: upstream}
		path := ledger.OwnLedgerPath(h.OwnRoot)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		list, err := h.ListRemote(s)
		var syntaxErr *json.SyntaxError
		if !errors.As(err, &syntaxErr) || list != nil {
			t.Fatalf("坏账应返回解析错误而非版本列表：list=%+v err=%v", list, err)
		}
	})

	t.Run("空根正常列出可安装版本", func(t *testing.T) {
		h := &Host{OwnRoot: t.TempDir(), Art: upstream}
		list, err := h.ListRemote(s)
		if err != nil || list == nil || list.Err != "" || len(list.Rows) != 1 {
			t.Fatalf("空根应列出上游版本：list=%+v err=%v", list, err)
		}
		row := list.Rows[0]
		if row.Version != "1.1.2" || row.Installed || row.Active || !row.Installable() {
			t.Fatalf("空根版本状态不符：%+v", row)
		}
	})
}
