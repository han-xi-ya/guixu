package ui

import (
	"github.com/vivaui/viva/ui"
	"guixu/internal/spec"
)

// singleFileImport reports whether this software's portable form is a single
// executable (optionally with a companion config) imported by picking the file,
// rather than a whole directory. Driven by spec data, not a hardcoded name.
func singleFileImport(id string) bool {
	s, ok := spec.Get(id)
	return ok && s.Quirks.SingleFileImport
}

type ImportLinkActions struct {
	Pick    func(id string, done func(string, error))
	Preview func(id, dir, version string, done func(string, func(func(error)), error))
	Link    func(id string, done func(string, error))
}
type localForm struct {
	path, version, message, preview string
	editing                         bool
	confirm                         func(func(error))
	busy                            bool
}

func (m *Model) BindImportLink(a ImportLinkActions) {
	m.importEntry, m.importPanel = nil, nil
	if a.Pick != nil && a.Preview != nil {
		forms := map[string]*localForm{}
		pick := func(c ui.C, id, label string, f *localForm) {
			if button(c.Key("choose-local"), label, buttonInline).Clicked() {
				f.busy = true
				f.message = "正在" + label + "…"
				a.Pick(id, func(path string, err error) {
					f.busy = false
					f.message = ""
					if err != nil {
						f.message = err.Error()
					} else if path != "" {
						f.path = path
						f.editing = true
					}
				})
			}
		}
		m.importEntry = func(c ui.C, id string) {
			f := forms[id]
			if f == nil {
				f = &localForm{}
				forms[id] = f
			}
			if f.busy || f.confirm != nil {
				return
			}
			if !singleFileImport(id) {
				pick(c, id, "选择版本目录", f)
			} else if !f.editing && button(c.Key("enter-local"), "导入本地 exe", buttonInline).Clicked() {
				f.editing = true
				f.message = ""
			}
		}
		m.importPanel = func(c ui.C, id string) {
			f := forms[id]
			if f == nil {
				return
			}
			singleFile := singleFileImport(id)
			switch {
			case f.busy:
				// Native picker, preview and copy callbacks restore the controls.
			case f.confirm != nil:
				ui.Wrap(c, f.preview)
				if button(c.Key("cancel-local"), "取消导入", buttonInline).Clicked() {
					*f = localForm{}
				} else if button(c.Key("confirm-local"), "确认导入", buttonInline).Clicked() {
					confirm := f.confirm
					f.confirm = nil
					f.preview = ""
					f.busy = true
					f.message = "正在复制并复核…"
					confirm(func(err error) {
						f.busy = false
						if err != nil {
							f.message = "导入失败：" + err.Error()
							return
						}
						*f = localForm{message: "已导入，生效版本未改变"}
						m.RefreshHosted(id)
					})
				}
			case f.editing:
				if singleFile {
					pick(c, id, "选择程序文件", f)
					if f.busy {
						return
					}
				}
				if singleFile {
					ui.TextField(c.Key("local-path"), &f.path, "程序或所在目录", "输入文件或目录路径")
					ui.TextField(c.Key("local-version"), &f.version, "版本号（可选）", "留空自动识别，可手动指定")
				} else {
					ui.Wrap(c, f.path)
					ui.TextField(c.Key("local-version"), &f.version, "版本号", "例如 0.14.0")
				}
				if button(c.Key("cancel-local"), "取消导入", buttonInline).Clicked() {
					*f = localForm{}
				} else if f.path != "" && (singleFile || f.version != "") && button(c.Key("preview-local"), "预览导入", buttonInline).Clicked() {
					f.busy = true
					f.message = "正在核对导入文件…"
					a.Preview(id, f.path, f.version, func(summary string, confirm func(func(error)), err error) {
						f.busy = false
						f.message = ""
						if err != nil {
							f.message = "无法预览：" + err.Error()
							return
						}
						f.preview = summary
						f.confirm = confirm
					})
				}
			}
			if f.message != "" {
				ui.Wrap(c, f.message)
			}
		}
	}
	if a.Link == nil {
		m.shortcutPanel = nil
		return
	}
	type shortcutState struct {
		busy    bool
		message string
	}
	shortcuts := make(map[string]shortcutState)
	m.shortcutPanel = func(c ui.C, id string) string {
		state := shortcuts[id]
		if button(c.Key("create-desktop-link"), "创建桌面快捷方式", buttonToolbar).Outline().Disabled(state.busy).Clicked() {
			shortcuts[id] = shortcutState{busy: true, message: "正在创建快捷方式…"}
			a.Link(id, func(path string, err error) {
				if err != nil {
					shortcuts[id] = shortcutState{message: "创建失败：" + err.Error()}
				} else {
					shortcuts[id] = shortcutState{message: "已创建：" + path + "（指向生效版本真身，换版本时自动跟链）"}
				}
			})
			state = shortcuts[id]
		}
		return state.message
	}
}
