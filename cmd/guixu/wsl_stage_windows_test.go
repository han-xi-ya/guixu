package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWSLStageFixture(t *testing.T) {
	for _, mode := range []string{"cancel-before-backup", "cancel-after-backup", "export-error", "import-error", "no-registration", "clone", "compact-error", "compact"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			p := instancePlan{op: "克隆", name: "Source", base: filepath.Join(root, "Source"), newName: "Copy", dir: filepath.Join(root, "Copy"), file: filepath.Join(root, "copy.tar")}
			if strings.HasPrefix(mode, "compact") {
				p.op = "压缩"
			}
			if e := os.Mkdir(p.base, 0700); e != nil {
				t.Fatal(e)
			}
			disk := filepath.Join(p.base, "ext4.vhdx")
			if e := os.WriteFile(disk, []byte("source"), 0600); e != nil {
				t.Fatal(e)
			}
			loc := map[string]string{p.name: p.base}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var phases []string
			m := wslStageMonitor{state: stageSnapshot{active: true, cancellable: true}, cancel: cancel}
			run := func(_ context.Context, exe string, args ...string) (string, error) {
				switch args[0] {
				case "--list":
					return "", nil
				case "--export":
					if e := os.WriteFile(args[2], []byte("backup"), 0600); e != nil {
						t.Fatal(e)
					}
					if mode == "export-error" {
						return "", errors.New("export failed")
					}
				case "--import":
					if mode == "import-error" {
						if e := os.WriteFile(filepath.Join(p.dir, "partial"), []byte("partial"), 0600); e != nil {
							t.Fatal(e)
						}
						return "", errors.New("import failed")
					}
					if mode != "no-registration" {
						loc[p.newName] = p.dir
					}
				case "-NoProfile":
					if mode == "compact-error" {
						return "", errors.New("optimize failed")
					}
				default:
					t.Fatalf("unexpected command: %s %v", exe, args)
				}
				return "", nil
			}
			detail, err := p.performStage(ctx, func() (map[string]string, error) { return loc, nil }, run, func(phase string, seal bool) error {
				phases = append(phases, phase)
				m.state.cancellable = !seal
				if seal || (mode == "cancel-before-backup" && len(phases) == 1) || (mode == "cancel-after-backup" && len(phases) == 2) {
					m.requestCancel()
				}
				return ctx.Err()
			})
			success := mode == "clone" || mode == "compact"
			if (err == nil) != success {
				t.Fatalf("err=%v, detail=%s", err, detail)
			}
			if strings.HasPrefix(mode, "cancel") && !errors.Is(err, context.Canceled) {
				t.Fatalf("not cancelled: %v", err)
			}
			b, e := os.ReadFile(p.file)
			if mode == "cancel-before-backup" || mode == "export-error" {
				if !errors.Is(e, os.ErrNotExist) {
					t.Fatalf("unexpected archive: %v", e)
				}
			} else if e != nil || string(b) != "backup" || !strings.Contains(detail, "已保存") {
				t.Fatalf("backup: %v %s", e, detail)
			}
			b, e = os.ReadFile(disk)
			if e != nil || string(b) != "source" || loc[p.name] != p.base {
				t.Fatal("source lost")
			}
			if mode == "import-error" {
				if _, e = os.Stat(filepath.Join(p.dir, "partial")); e != nil {
					t.Fatal(e)
				}
			} else if mode != "clone" {
				if _, e = os.Stat(p.dir); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("unexpected destination", e)
				}
			}
			if success || mode == "compact-error" || mode == "import-error" || mode == "no-registration" {
				last := "导入克隆（不可取消）"
				if p.op == "压缩" {
					last = "原地压缩 VHDX（不可取消）"
				}
				if !slices.Equal(phases, []string{"导出 tar 备份", "复查实例和路径（备份已保存）", last}) {
					t.Fatal(phases)
				}
			}
		})
	}
}
