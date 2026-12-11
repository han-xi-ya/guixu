package engine

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

func dbxVersions(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	book := ledger.NewOwnLedger(root)
	s, _ := spec.Get("dbx")
	// Copy the test helper, never start an installed database client.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1", "2"} {
		dir := dataroot.VersionDirIn(root, s.ID, v)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, rel := range s.Layout.Required {
			if err := os.WriteFile(filepath.Join(dir, rel), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		src, err := os.Open(self)
		if err != nil {
			t.Fatal(err)
		}
		dst, err := os.Create(filepath.Join(dir, s.Process.Exe))
		if err != nil {
			src.Close()
			t.Fatal(err)
		}
		_, err = io.Copy(dst, src)
		src.Close()
		if closeErr := dst.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, v, ledger.TakeoverRecord{})
	}
	if err := book.SetActive(s.ID, "1", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	return root, dataroot.VersionDirIn(root, s.ID, "1"), dataroot.VersionDirIn(root, s.ID, "2")
}

func TestDBXProfileChild(t *testing.T) {
	if filepath.Base(os.Args[0]) != "DBX.exe" {
		t.Skip("fixture child only")
	}
	path := filepath.Join(os.Getenv("DBX_DATA_DIR"), "fixture.txt")
	switch os.Args[len(os.Args)-1] {
	case "write":
		if err := os.WriteFile(path, []byte("retained"), 0600); err != nil {
			t.Fatal(err)
		}
	case "read":
		if b, err := os.ReadFile(path); err != nil || string(b) != "retained" {
			t.Fatalf("second version read %q: %v", b, err)
		}
	default:
		t.Fatal("unknown fixture action")
	}
}

func TestDBXSharedProfileSurvivesSwitchAndLastRemoval(t *testing.T) {
	root, one, two := dbxVersions(t)
	other := t.TempDir()
	t.Setenv("DBX_DATA_DIR", other)
	run := func(dir, action string) {
		t.Helper()
		cmd, err := portableProfileCommand(root, "dbx", filepath.Join(dir, "DBX.exe"), []string{"-test.run=^TestDBXProfileChild$", action})
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run(one, "write")
	if err := SelectLocalVersion(root, "dbx", "2"); err != nil {
		t.Fatal(err)
	}
	r := removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}
	if _, err := r.Uninstall("dbx", "1", "dbx@1"); err != nil {
		t.Fatal(err)
	}
	run(two, "read")
	if _, err := r.Uninstall("dbx", "2", "dbx@2"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "dbx", "fixture.txt"))
	if err != nil || strings.TrimSpace(string(b)) != "retained" {
		t.Fatalf("lost shared data: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(other, "fixture.txt")); !os.IsNotExist(err) {
		t.Fatal("wrote outside managed profile", err)
	}
}

func TestDBXLegacyProfileBlocksSwitchStartAndRemoval(t *testing.T) {
	for _, version := range []string{"1", "2"} {
		t.Run(version, func(t *testing.T) {
			root, _, _ := dbxVersions(t)
			dir := dataroot.VersionDirIn(root, "dbx", version)
			data := filepath.Join(dir, "data")
			if err := os.Mkdir(data, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(data, "fixture.sqlite-wal")
			if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := SelectLocalVersion(root, "dbx", "2"); err == nil {
				t.Fatal("changed version despite old portable data")
			}
			if _, err := portableProfileCommand(root, "dbx", filepath.Join(dir, "DBX.exe"), nil); err == nil {
				t.Fatal("silently redirected away from existing data")
			}
			r := removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}
			for _, confirmation := range []string{"", "dbx@" + version} {
				if _, err := r.Uninstall("dbx", version, confirmation); err == nil {
					t.Fatal("allowed removal despite old portable data")
				}
			}
			book, err := ledger.ReadOwnLedger(root)
			if err != nil || book.Entries["dbx"].ActiveVersion != "1" {
				t.Fatal("active version changed", err)
			}
			if b, err := os.ReadFile(file); err != nil || string(b) != "fixture" {
				t.Fatal("lost portable data", err)
			}
		})
	}
}
