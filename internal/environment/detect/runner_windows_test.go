package detect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionProbeBatchPathIsData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "npm & tools %PATH% !")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "npm.cmd")
	if err := os.WriteFile(shim, []byte("@echo off\r\necho args=%* network=%COREPACK_ENABLE_NETWORK% pin=%COREPACK_ENABLE_AUTO_PIN% toolchain=%GOTOOLCHAIN%\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runVersionCommand(context.Background(), shim, []string{"--version"})
	if err != nil || strings.TrimSpace(out) != "args=--version network=0 pin=0 toolchain=local" {
		t.Fatalf("version probe: %q, %v", out, err)
	}
}
