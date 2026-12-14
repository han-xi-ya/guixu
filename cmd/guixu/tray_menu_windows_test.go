package main

import (
	"testing"
)

func TestExeIconPixels(t *testing.T) {
	pix, w, h, stride := exeIconRGBA(`C:\Windows\System32\notepad.exe`)
	if len(pix) == 0 || w != 64 || h != 64 || stride != 256 {
		t.Fatalf("notepad 图标抽取失败：%d %d %d %d", len(pix), w, h, stride)
	}
	opaque := 0
	for i := 3; i < len(pix); i += 4 {
		if pix[i] > 200 {
			opaque++
		}
	}
	if opaque < 64 {
		t.Fatalf("图标几乎全透明：%d 像素", opaque)
	}
	if pix2, _, _, _ := exeIconRGBA(`C:\no-such-file-9f3.exe`); len(pix2) != 0 {
		t.Fatal("坏路径应给空")
	}
}
