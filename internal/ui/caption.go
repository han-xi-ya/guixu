package ui

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// brandWordmark is the on-screen caption word; the full window title stays in
// app.Config.Title (taskbar/tray) and is no longer repeated on the caption.
const brandWordmark = "归墟"

// WindowCaption extends both shell surfaces up to the window's top edge.
// The brand sits in the rail column beside the icon; the caption middle stays
// empty so window dragging and the caption buttons keep their zones.
func WindowCaption(c ui.C, height float32, icon gfx.Bitmap) {
	t := tokensFor(*c.Theme())
	left, right := c.TitlebarInsets()
	ui.Row(c.Key("window-caption")).FillWidth().Height(height).Shrink(0).Background(t.Surface).MovesWindow().Children(func() {
		ui.Row(c.Key("caption-brand")).Width(railWidthFor(c.Bounds().Width)).Shrink(0).FillHeight().Background(t.Sidebar).
			Items(ui.Center).Gap(space8).PadLeft(left + space8).MovesWindow().Children(func() {
			if icon.Width > 0 {
				ui.Image(c, icon).Size(16, 16)
			}
			ui.Text(c, brandWordmark).FontSize(13).Bold().Color(t.RowText)
		})
		ui.Row(c).Grow(1).FillHeight().PadRight(right).MovesWindow()
	})
}
