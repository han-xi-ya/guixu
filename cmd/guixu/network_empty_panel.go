package main

import vivaui "github.com/vivaui/viva/ui"

func networkEmptyPanel(c vivaui.C, title, hint string) {
	vivaui.Column(c.Key("empty")).FillWidth().Pad(14).Gap(4).Radius(8).Background(c.Theme().Muted).Children(func() {
		vivaui.Wrap(c, title).Bold()
		vivaui.Wrap(c, hint).Muted()
	})
}
