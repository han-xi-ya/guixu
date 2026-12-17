package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/app"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/migrate"
	"guixu/internal/platform/windows/desktoplink"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

func wireImportLink(m *ui.Model, inv *app.Invalidator) {
	m.BindImportLink(ui.ImportLinkActions{
		Pick: func(id string, done func(string, error)) {
			go func() {
				var path string
				var err error
				if s, ok := spec.Get(id); ok && s.Quirks.SingleFileImport {
					var files []string
					files, err = app.OpenFiles(app.OpenFileOptions{Title: "选择程序文件", Filters: []app.FileFilter{{Name: "Windows 可执行文件", Pattern: "*.exe"}}})
					if err == nil && len(files) > 0 {
						path = files[0]
					}
				} else {
					path, err = app.OpenDirectory(app.OpenDirectoryOptions{Title: "选择包含程序文件的版本目录"})
				}
				if errors.Is(err, app.ErrCanceled) {
					path, err = "", nil
				}
				inv.Post(func() { done(path, err) })
			}()
		},
		Preview: func(id, dir, version string, done func(string, func(func(error)), error)) {
			go func() {
				s, ok := spec.Get(id)
				if !ok {
					inv.Post(func() { done("", nil, fmt.Errorf("未登记的软件：%s", id)) })
					return
				}
				p, apply, err := migrate.PreviewLocal(dataroot.Root(), dir, version, s)
				inv.Post(func() {
					if err != nil {
						done("", nil, err)
						return
					}
					done(p.String()+" · 锚点："+p.Anchor+"；只复制文件，不切换生效版本。", func(finish func(error)) { go func() { err := apply(); inv.Post(func() { finish(err) }) }() }, nil)
				})
			}()
		},
		Link: func(id string, done func(string, error)) {
			go func() { path, err := createActiveLink(id); inv.Post(func() { done(path, err) }) }()
		},
	})
}

func createActiveLink(id string) (string, error) {
	exe, err := activeAnchorExe(id)
	if err != nil {
		return "", err
	}
	s, _ := spec.Get(id)
	if s.Quirks.SharedProfile != "" {
		if err := engine.PrepareActiveProfile(dataroot.Root(), id, exe); err != nil {
			return "", err
		}
	}
	path, err := desktoplink.Create(s.NameCN, exe)
	if err != nil {
		return "", err
	}
	recordHostedLink(id, path)
	return path, nil
}

// activeAnchorExe 是 id 当前生效版本真身的绝对路径（锚点解到版本目录内）。
func activeAnchorExe(id string) (string, error) {
	s, ok := spec.Get(id)
	if !ok {
		return "", fmt.Errorf("未登记的软件：%s", id)
	}
	root := dataroot.Root()
	v, err := (engine.LocalProcess{}).ActiveVersion(id)
	if err != nil {
		return "", err
	}
	dir, err := (engine.OwnCatalog{Root: root}).InstalledPath(id, v)
	if err != nil {
		return "", err
	}
	rel, err := engine.AnchorPath(dir, s)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, rel), nil
}

// ---- 快捷方式记录：<root>/state/desktop-links.json = {软件 id: .lnk 路径}
//
// 记录只用来认"这条链是归墟建的"——版本切换/卸载后据此跟链或清账，
// 绝不乱动机主自己放的同名快捷方式（Create 的不覆盖闸是同一纪律）。

const linkRecordsFile = "desktop-links.json"

func linkRecordsPath() string { return filepath.Join(dataroot.StateDir(), linkRecordsFile) }

func readLinkRecords() map[string]string {
	records := map[string]string{}
	b, err := os.ReadFile(linkRecordsPath())
	if err != nil {
		return records
	}
	_ = json.Unmarshal(b, &records)
	return records
}

func writeLinkRecords(records map[string]string) {
	path := linkRecordsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	b, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func recordHostedLink(id, path string) {
	records := readLinkRecords()
	records[id] = path
	writeLinkRecords(records)
}

// refreshHostedLink 在生效版本变化后调用：链还在就把 .lnk 改指新版真身；
// 链已被删就清账；解析不出新版真身（如刚卸载完）也清账留话给界面。
func refreshHostedLink(id string) {
	records := readLinkRecords()
	path, ok := records[id]
	if !ok {
		return
	}
	if _, err := os.Lstat(path); err != nil {
		delete(records, id)
		writeLinkRecords(records)
		return
	}
	exe, err := activeAnchorExe(id)
	if err != nil {
		return // 版本树暂时给不出真身：留着旧链，下次动作再跟
	}
	if err := desktoplink.Repoint(path, exe); err != nil {
		delete(records, id)
	}
	writeLinkRecords(records)
}
