//go:build guixu_gui

package main

import "errors"

func runCheck() error {
	return errors.New("GUI 发布版不含验收工具；开发自检请另建：go build -trimpath -o build/guixu-cli.exe ./cmd/guixu，再跑 guixu-cli.exe check")
}
