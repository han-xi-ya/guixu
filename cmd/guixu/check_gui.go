//go:build guixu_gui

package main

import "errors"

func runCheck() error {
	return errors.New("GUI 发布版不含验收工具；请在终端运行 guixu-cli.exe check")
}
