// Package assets exposes the product artwork embedded in the executable.
package assets

import (
	_ "embed"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/app/iconpng"
)

//go:embed logo-256.png
var windowPNG []byte

// WindowIcon supplies the native title bar, taskbar and task switcher.
func WindowIcon() (app.WindowIcon, error) {
	return iconpng.Decode(windowPNG)
}
