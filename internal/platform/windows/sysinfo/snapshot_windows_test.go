package sysinfo

import (
	"errors"
	"testing"
	"unsafe"
)

func TestSectionPreservesPartialResult(t *testing.T) {
	var value int
	var warnings []string
	collectSection("处理器", &value, func() (int, error) { return 8, errors.New("部分受限") }, &warnings)
	if value != 8 || len(warnings) != 1 || warnings[0] != "处理器：部分受限" {
		t.Fatal(value, warnings)
	}
}
func TestSnapshotReadOnly(t *testing.T) {
	r := Snapshot()
	if r.Machine.Hostname == "" || r.Memory.TotalBytes == 0 || r.Memory.AvailableBytes > r.Memory.TotalBytes || r.CPU.Logical < 1 {
		t.Fatalf("未得到有效的本机基本信息，告警：%v", r.Errors)
	}
}
func TestDisplayModeABI(t *testing.T) {
	var d devModeW
	if unsafe.Sizeof(d) != 220 || unsafe.Offsetof(d.Size) != 68 || unsafe.Offsetof(d.PelsWidth) != 172 {
		t.Fatal("DEVMODEW does not match Windows ABI")
	}
}
