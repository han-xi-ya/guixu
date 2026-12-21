package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

// Only the UI thread reads or writes busy and the form.
type instancePathPicker struct{ busy bool }

func (p *instancePathPicker) buttons(c ui.C, inv *app.Invalidator, form *instancePlan, busy bool, msg *string) {
	choose := func(directory bool) {
		snapshot := *form
		p.start(func(f func()) { inv.Post(f) }, func() (string, error) {
			return pickInstancePath(snapshot, directory)
		}, func(path string, err error) {
			if err != nil {
				*msg = err.Error()
			} else {
				if directory {
					form.dir = path
				} else {
					form.file = path
				}
				*msg = ""
			}
		})
	}
	if form.needsDir() && gx.Button(c.Key("pick-target"), "选择父目录并输入新目录名", gx.ButtonInline).Outline().Disabled(busy || p.busy).Clicked() {
		choose(true)
	}
	if form.needsFile() {
		label := "选择归档输出路径"
		if form.importing() {
			label = "选择导入归档"
		}
		if gx.Button(c.Key("pick-archive"), label, gx.ButtonInline).Outline().Disabled(busy || p.busy).Clicked() {
			choose(false)
		}
	}
}

func (p *instancePathPicker) start(post func(func()), pick func() (string, error), apply func(string, error)) {
	if p.busy {
		return
	}
	p.busy = true
	go func() {
		path, err := pick()
		post(func() {
			p.busy = false
			if !errors.Is(err, app.ErrCanceled) {
				apply(path, err)
			}
		})
	}()
}

func pickInstancePath(form instancePlan, directory bool) (string, error) {
	ext := form.extension()
	filter := []app.FileFilter{{Name: strings.ToUpper(ext) + " 归档", Pattern: "*." + ext}}
	if !directory && form.importing() {
		files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择导入归档", Filters: filter})
		if err != nil {
			return "", err
		}
		if len(files) != 1 {
			return "", errors.New("请选择一个归档文件")
		}
		if !form.accepts(files[0]) {
			return "", fmt.Errorf("请选择 .%s 文件", ext)
		}
		return files[0], nil
	}

	// SaveFile only returns a path; unlike creating a folder in a folder
	// picker, typing its name here leaves the target absent for execution.
	var opts app.SaveFileOptions
	if directory {
		opts.Title = "选择父目录并输入尚不存在的目标目录名（不会创建目录）"
		opts.SuggestedName = form.newName
		if form.dir != "" {
			opts.SuggestedName = filepath.Base(form.dir)
		}
	} else {
		opts = app.SaveFileOptions{Title: "选择尚不存在的归档输出文件", DefaultExtension: ext, Filters: filter}
		if form.file != "" && form.accepts(form.file) {
			opts.SuggestedName = filepath.Base(form.file)
		} else if form.name != "" {
			opts.SuggestedName = form.name + "." + ext
		}
	}
	path, err := app.SaveFile(opts)
	if err != nil {
		return "", err
	}
	if !directory && !form.accepts(path) {
		return "", fmt.Errorf("请选择 .%s 文件", ext)
	}
	if _, err := os.Lstat(path); err == nil {
		return "", errors.New("为防止覆盖，请选择不存在的目标")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, nil
}
