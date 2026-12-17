package ui

import (
	"embed"
	"image"
	"image/draw"
	"image/png"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"guixu/internal/systemtool"
)

// Brand artwork and tools/mkfeatureicons.py pictograms share the same asset
// namespace as the catalog, so a tool keeps its icon across every view.
//
//go:embed logos/*.png
var logoFiles embed.FS

const listLogoSize = 22

var softwareLogos = func() map[string]ui.Bitmap {
	entries, err := logoFiles.ReadDir("logos")
	if err != nil {
		panic(err)
	}
	result := make(map[string]ui.Bitmap, len(entries))
	for i, entry := range entries {
		f, err := logoFiles.Open("logos/" + entry.Name())
		if err != nil {
			panic(err)
		}
		src, err := png.Decode(f)
		f.Close()
		if err != nil {
			panic(err)
		}
		// Use the artwork extent, not the vendor's tile margins, for sizing.
		b := src.Bounds()
		left, top, right, bottom := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if _, _, _, a := src.At(x, y).RGBA(); a != 0 {
					left, top = min(left, x), min(top, y)
					right, bottom = max(right, x+1), max(bottom, y+1)
				}
			}
		}
		if right <= left || bottom <= top {
			panic("empty icon: " + entry.Name())
		}
		w, h := right-left, bottom-top
		side := max(w, h)
		rgba := image.NewRGBA(image.Rect(0, 0, side, side))
		dst := image.Rect(0, 0, w, h).Add(image.Pt((side-w)/2, (side-h)/2))
		draw.Draw(rgba, dst, src, image.Pt(left, top), draw.Src)
		p := rgba.Pix
		for j := 0; j < len(p); j += 4 {
			p[j], p[j+2] = p[j+2], p[j]
		}
		result[strings.TrimSuffix(entry.Name(), ".png")] = ui.Bitmap{Pix: p, Width: rgba.Bounds().Dx(), Height: rgba.Bounds().Dy(), Stride: rgba.Stride, ID: 0x47580000 + uint64(i)}
	}
	// File names use hyphens because Windows forbids the shortcut namespace's colon.
	for tool := range systemtool.Catalog() {
		assetID := "system-" + tool.ID
		if bitmap, ok := result[assetID]; ok {
			result[tool.ShortcutID()] = bitmap
			delete(result, assetID)
		}
	}
	return result
}()

// ListLogo is the fixed artwork slot used by sidebar, catalog and list rows.
//
// 没有美术的 id **整格不画**：不预留 22px 空槽，标题自然左移；
// 返回 false，调用方想补自己的兜底再补。
func ListLogo(c ui.C, id string) bool {
	if _, ok := softwareLogos[id]; !ok {
		return false
	}
	drawn := false
	ui.Row(c).Size(listLogoSize, listLogoSize).Shrink(0).Children(func() { drawn = Logo(c, id, listLogoSize) })
	return drawn
}

// Logo paints the catalog artwork for id, reporting false when the catalog has
// none so the caller can fall back to its own placeholder.
func Logo(c ui.C, id string, size float32) bool {
	bitmap, ok := softwareLogos[id]
	if !ok {
		return false
	}
	ui.Image(c, bitmap).Size(size, size).Shrink(0)
	return true
}

// LogoPixels hands the same artwork to native surfaces that cannot paint a
// ui.Bitmap, such as the quick wheel's Win32 icon.
func LogoPixels(id string) (gfx.Bitmap, bool) {
	bitmap, ok := softwareLogos[id]
	return bitmap, ok
}
