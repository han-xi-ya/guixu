package wechat

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLocalAttachmentRoundtrip 钉住本机发出附件的会话卡片链路：登记→预览直读盘、
// 保存到下载走副本、定位指回源文件、非图片档拒绝预览。
func TestLocalAttachmentRoundtrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "pic.jpg")
	payload := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3}
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Service{
		attachments: newAttachmentStore(filepath.Join(dir, "wx")),
		chat:        map[string][]ChatEntry{},
	}
	id, err := s.attachments.registerLocal("acc1", "pic.jpg", src, kindImage)
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.PreviewInboundImage(id)
	if err != nil || string(data) != string(payload) {
		t.Fatalf("本地预览失败：%v %q", err, data)
	}
	// 文件被移走：如实报错，不演空图。
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewInboundImage(id); err == nil {
		t.Fatal("源文件没了必须报错")
	}

	// 保存走"下载"副本。
	src2 := filepath.Join(dir, "doc.bin")
	if err := os.WriteFile(src2, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	id2, err := s.attachments.registerLocal("acc1", "doc.bin", src2, kindFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewInboundImage(id2); err == nil {
		t.Fatal("非图片档不得走图片预览")
	}
	dl := filepath.Join(dir, "Downloads")
	s.DownloadsDir = func() string { return dl }
	path, err := s.SaveInboundFile(id2)
	if err != nil || filepath.Dir(path) != dl {
		t.Fatalf("本地附件保存失败：%v %s", err, path)
	}
	if b, _ := os.ReadFile(path); string(b) != "abc" {
		t.Fatal("副本内容不对")
	}
	var revealed string
	s.RevealFile = func(p string) error { revealed = p; return nil }
	if err := s.RevealAttachment(id2); err != nil || revealed != src2 {
		t.Fatalf("定位应指回源文件：%v %s", err, revealed)
	}
	var opened string
	s.OpenFile = func(p string) error { opened = p; return nil }
	if p, err := s.OpenInboundFile(id2); err != nil || p != src2 || opened != src2 {
		t.Fatalf("打开应直接用源文件：%v %s→%s", err, p, opened)
	}
}
