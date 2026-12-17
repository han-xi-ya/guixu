package main

import (
	"fmt"
	"strconv"
	"sync/atomic"

	"github.com/skip2/go-qrcode"
	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"

	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// qrToolSeq 给每个二维码位图分配唯一纹理 ID（位图内容变则换 ID，避免缓存串图）。
// 取一个与 wifi(1<<48)/wechat(1<<49)/fileshare(1<<50)/软件图标都错开的低位前缀。
var qrToolSeq atomic.Uint64

// newQRCodeView 是内置的「二维码生成」工具页：输入内容 → 现场渲染二维码位图，
// 可选尺寸/容错级别，支持复制图片与复制文本。复用已在用的 go-qrcode，零新依赖，
// 纯本地图像、不联网、不保存内容（渲染套路同 wifi_qr_windows.go）。
func newQRCodeView() func(ui.C) {
	sizes := []int{160, 240, 320}
	levels := []string{"Low", "Medium", "High", "Highest"}
	levelOf := map[string]qrcode.RecoveryLevel{
		"Low": qrcode.Low, "Medium": qrcode.Medium, "High": qrcode.High, "Highest": qrcode.Highest,
	}
	levelName := map[string]string{"Low": "L · 7%", "Medium": "M · 15%", "High": "Q · 25%", "Highest": "H · 30%"}
	levelShort := map[string]string{"Low": "L", "Medium": "M", "High": "Q", "Highest": "H"}
	st := struct {
		content string
		size    int
		level   string
		bmp     ui.Bitmap
		png     []byte
		msg     string
		bad     bool
		built   string // 上次生成的 content|size|level 指纹，变了才重画
	}{}
	st.size, st.level = 240, "Medium"
	keyOf := func() string {
		return st.content + "\x00" + strconv.Itoa(st.size) + "\x00" + st.level
	}
	rebuild := func() {
		key := keyOf()
		st.bmp, st.png = ui.Bitmap{}, nil
		if st.content == "" {
			st.msg, st.bad, st.built = "输入内容后自动生成二维码", false, key
			return
		}
		q, err := qrcode.New(st.content, levelOf[st.level])
		if err != nil {
			st.msg, st.bad, st.built = "生成失败："+err.Error(), true, key
			return
		}
		rows := q.Bitmap()
		cell := st.size / len(rows)
		if cell < 1 {
			cell = 1
		}
		n := len(rows) * cell
		pix := make([]byte, n*n*4)
		for y := range n {
			for x := range n {
				v := byte(255)
				if rows[y/cell][x/cell] {
					v = 0
				}
				j := 4 * (y*n + x)
				pix[j], pix[j+1], pix[j+2], pix[j+3] = v, v, v, 255
			}
		}
		st.bmp = ui.Bitmap{Pix: pix, Width: n, Height: n, Stride: n * 4, ID: 1<<44 | qrToolSeq.Add(1)}
		if png, err := q.PNG(n); err == nil {
			st.png = png
		}
		st.msg, st.bad, st.built = "", false, key
	}
	return func(c ui.C) {
		if keyOf() != st.built {
			rebuild()
		}
		shell := gx.PageShell{
			ID:      spec.FeatureQRCode,
			Kind:    "开发工具",
			Title:   "二维码生成",
			Summary: "把文本、网址或其它内容生成二维码：纯本地图像，不联网、不保存内容。",
			Scroll:  func(string) string { return "滚动二维码工具" },
		}
		shell.View(c, func(string) {
			gx.SectionCard(c, "内容", func() {
				ui.TextArea(c, &st.content, "", "文本 / URL / 名片 / Wi-Fi 配置…").FillWidth().Height(120)
				ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("%d 字符", len([]rune(st.content)))).Muted()
					ui.Spacer(c).Grow(1)
					if ui.Button(c, "清空").Ghost().Clicked() {
						st.content, st.msg, st.bad = "", "", false
					}
				})
			})
			gx.SectionCard(c, "选项", func() {
				ui.Row(c).FillWidth().Gap(24).Items(ui.Start).Children(func() {
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "尺寸").Muted()
						ui.Tabs(c, &st.size, sizes, func(v int) string { return strconv.Itoa(v) + " px" }).Line()
					})
					ui.Column(c).Gap(4).Children(func() {
						ui.Text(c, "容错级别").Muted()
						ui.Tabs(c, &st.level, levels, func(v string) string { return levelName[v] }).Line()
					})
				})
			})
			if st.bmp.Width > 0 {
				gx.SectionCard(c, "二维码", func() {
					ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
						ui.Column(c).Gap(12).Items(ui.Center).Children(func() {
							ui.Row(c).Pad(10).Radius(8).Border(1, c.Theme().Border).Items(ui.Center).Children(func() {
								ui.Image(c, st.bmp).Size(float32(st.bmp.Width), float32(st.bmp.Height)).Shrink(0)
							})
							ui.Text(c, fmt.Sprintf("%d × %d px · 容错 %s", st.bmp.Width, st.bmp.Height, levelShort[st.level])).Muted()
							ui.Flow(c).Gap(8).Items(ui.Center).Children(func() {
								if ui.Button(c, "复制图片").Outline().Clicked() {
									if err := vivaapp.SetClipboardImage(st.png); err != nil {
										st.msg, st.bad = "复制图片失败："+err.Error(), true
									} else {
										st.msg, st.bad = "二维码图片已复制到剪贴板", false
									}
								}
								if ui.Button(c, "复制内容").Ghost().Clicked() {
									if err := ui.SetClipboardText(st.content); err != nil {
										st.msg, st.bad = "复制失败："+err.Error(), true
									} else {
										st.msg, st.bad = "内容已复制到剪贴板", false
									}
								}
							})
						})
					})
				})
			}
			if st.msg != "" {
				line := ui.Wrap(c, st.msg)
				if st.bad {
					line.Color(c.Theme().Danger)
				} else {
					line.Muted()
				}
			}
		})
	}
}
