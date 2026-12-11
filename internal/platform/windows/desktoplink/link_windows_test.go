package desktoplink

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readLink 直接解析 .lnk 二进制拿 TargetPath 与 Arguments。
//
// 不用 WScript 回读：runner 上 COM 对刚移动的 .lnk 会静默返回**空 shortcut**
// （CreateShortcut 读不了就新建一个空的，exit 0，把断言拖进环境噪声——
// 10 秒重试实测也救不回来）。.lnk 格式是公开的，自己解析最诚实。
func readLink(t *testing.T, link string) (string, string) {
	t.Helper()
	b, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("readback: %v", err)
	}
	if len(b) < 76 || binary.LittleEndian.Uint32(b[:4]) != 0x0000004C {
		t.Fatalf("%s 不是合法 .lnk（签名缺失）", link)
	}
	flags := binary.LittleEndian.Uint32(b[20:24])
	off := 76
	if flags&0x1 != 0 { // ItemIDList：长度字段**不含**自身 2 字节（MS-SHLLINK）
		if off+2 > len(b) {
			t.Fatal("截断的 IDList")
		}
		off += 2 + int(binary.LittleEndian.Uint16(b[off:off+2]))
	}
	local := ""
	if flags&0x2 != 0 { // LinkInfo：0 尺寸 / 4 头尺寸 / 8 标志 / 12 卷偏移 / **16 本地路径偏移**
		if off+20 > len(b) {
			t.Fatal("截断的 LinkInfo")
		}
		size := int(binary.LittleEndian.Uint32(b[off : off+4]))
		lb := int(binary.LittleEndian.Uint32(b[off+16 : off+20]))
		if size <= 0 || off+size > len(b) || off+lb >= off+size {
			t.Fatal("LinkInfo 越界")
		}
		s := off + lb
		e := s
		for e < off+size && b[e] != 0 {
			e++
		}
		local = string(b[s:e]) // ANSI 本地路径；测试路径纯 ASCII
		off += size
	}
	// StringData 依次：Name / RelativePath / WorkingDir / Arguments
	var sd [4]string
	for i := 0; i < 4; i++ {
		if flags&(0x4<<i) == 0 {
			continue
		}
		if off+2 > len(b) {
			t.Fatal("截断的 StringData")
		}
		n := int(binary.LittleEndian.Uint16(b[off:off+2])) * 2
		off += 2
		if off+n > len(b) {
			t.Fatal("StringData 越界")
		}
		units := make([]uint16, n/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(b[off+2*i : off+2*i+2])
		}
		sd[i] = string(utf16.Decode(units))
		off += n
	}
	return local, sd[3]
}

// longPath 展开 8.3 短名（runner 的 TEMP 常是 RUNNER~1，而 WScript 存
// 的是展开后的长路径——不归一就是字符串假不等）。失败原样返回。
func longPath(p string) string {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	proc := kernel32.NewProc("GetLongPathNameW")
	wid, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, 8192)
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(wid)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) >= len(buf) {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

func TestDesktopLinkPointsToHostedExeAndDoesNotReplace(t *testing.T) {
	dir := t.TempDir()
	// "托管真身"用自造文件：os.Executable() 在 runner 上是 8.3 短路径
	// （RUNNER~1），WScript 存短读长的口径差会把断言拖进环境噪声。
	exe := filepath.Join(dir, "hosted.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	link, err := createIn(dir, "测试 轻截", exe)
	if err != nil {
		t.Fatal(err)
	}
	gotTarget, gotArgs := readLink(t, link)
	if filepath.Clean(longPath(gotTarget)) != filepath.Clean(longPath(exe)) {
		t.Fatalf("target=%q want %q", gotTarget, exe)
	}
	if gotArgs != "" {
		t.Fatalf("快捷方式不该带参数，got %q", gotArgs)
	}
	// 换指（版本切换跟链）：指到另一个**真实存在**的文件 ——
	// runner 的 WScript 对不存在的 TargetPath 会存成空串（本机宽容，runner 严苛），
	// 虚拟路径测不了真实回读口径。
	other := filepath.Join(dir, "next.exe")
	if err := os.WriteFile(other, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Repoint(link, other); err != nil {
		t.Fatal(err)
	}
	if got, _ := readLink(t, link); filepath.Clean(longPath(got)) != filepath.Clean(longPath(other)) {
		t.Fatalf("repoint target=%q want %q", got, other)
	}
	// 同名他人条目绝不覆盖（含 Repoint 只认 .lnk 的闸）。
	foreign := filepath.Join(dir, "foreign.txt")
	if err := os.WriteFile(foreign, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Repoint(foreign, exe); err == nil {
		t.Fatal("repoint accepted non-lnk path")
	}
	if _, err := os.ReadFile(foreign); err != nil {
		t.Fatalf("foreign entry changed: %v", err)
	}
}
