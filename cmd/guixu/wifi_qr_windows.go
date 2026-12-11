package main

import (
	"github.com/skip2/go-qrcode"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/wifiprofiles"
	"strings"
	"sync/atomic"
)

var qrSerial atomic.Uint64
var escapeWifi = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, ":", `\:`, `"`, `\"`)

func wifiPayload(s wifiprofiles.Share) string {
	text := "WIFI:T:" + s.Security + ";S:" + escapeWifi.Replace(s.SSID) + ";"
	if s.Password != "" {
		text += "P:" + escapeWifi.Replace(s.Password) + ";"
	}
	if s.Hidden {
		text += "H:true;"
	}
	return text + ";"
}
func wifiQR(s wifiprofiles.Share) (ui.Bitmap, error) {
	q, err := qrcode.New(wifiPayload(s), qrcode.Medium)
	if err != nil {
		return ui.Bitmap{}, err
	}
	rows := q.Bitmap()
	scale := max(1, 224/len(rows))
	n := len(rows) * scale
	pix := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			v := byte(255)
			if rows[y/scale][x/scale] {
				v = 0
			}
			j := 4 * (y*n + x)
			pix[j], pix[j+1], pix[j+2], pix[j+3] = v, v, v, 255
		}
	}
	return ui.Bitmap{Pix: pix, Width: n, Height: n, Stride: n * 4, ID: 1<<48 | qrSerial.Add(1)}, nil
}
