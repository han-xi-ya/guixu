//go:build windows

package taskbartb

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// u16le 把 ASCII 片段编成 UTF-16 LE 字节（无 BOM），供盘上产物断言用。
func u16le(s string) []byte { return encodeINI(s, encUTF16LE)[2:] }

// realSampleUTF16 把机主实测的 TaskbarTB.ini 样本（ini_template.txt 即其全文，
// 仅 WhiteTextOriginal 拨回出厂的 -1、HideTrayIcon 拨成归墟默认的 1）编成软件真实落盘的
// UTF-16 LE + BOM + CRLF 形状。断言的键位与取值逐字对照 1.52 写出的文件。
func realSampleUTF16(t *testing.T) []byte {
	t.Helper()
	s := strings.ReplaceAll(string(iniTemplate), "\n", "\r\n")
	return encodeINI(s, encUTF16LE)
}

// TestParseRealSample 用实测样本钉死键位口径：每个字段的值必须与真文件一致。
func TestParseRealSample(t *testing.T) {
	d, err := parseINI(realSampleUTF16(t))
	if err != nil {
		t.Fatal(err)
	}
	c := d.config()
	if want := DefaultConfig(); c != want {
		t.Fatalf("实测样本解出的配置与出厂默认不符：\n got %+v\nwant %+v", c, want)
	}
	// 逐键断言（不靠 DefaultConfig 兜圈）：形状变了这里先红。
	for _, kv := range []struct{ key, raw string }{
		{"mode", "0"}, {"color", "#000000"}, {"opacity", "0"},
		{"maximizedmode", "-1"}, {"maximizedopacity", "0"}, {"maximizedoverlap", "1"},
		{"autoreapply", "1"}, {"pauseonfullscreen", "0"}, {"restoreonexit", "1"},
		{"win11moduledisabled", "0"}, {"autowhitetext", "1"},
		{"traymode", "-1"}, {"trayopacity", "0"}, {"traycolor", "#000000"},
		{"taskbaroverflowfollow", "1"}, {"quicksettingsfollow", "0"},
		{"quicksettingswhitetext", "0"}, {"paneloverwindow", "1"},
		{"log", "1"}, {"hidetrayicon", "1"}, {"startmenunormal", "0"},
	} {
		if got, ok := d.keyValue[kv.key]; !ok || got != kv.raw {
			t.Fatalf("样本键位对不上：%s got %q(ok=%v) want %q", kv.key, got, ok, kv.raw)
		}
	}
	if c.Mode != 0 || c.MaximizedMode != -1 || c.TrayMode != -1 || c.PanelOverWindow != 1 {
		t.Fatalf("枚举位读错： %+v", c)
	}
	if !c.AutoReapply || !c.RestoreOnExit || !c.AutoWhiteText || c.PauseOnFullscreen {
		t.Fatalf("开关位读错： %+v", c)
	}
}

// TestRoundTripByteIdentical：原样读写幂等——不改动任何字段时，
// 解析再序列化必须一字不差（未知键、注释、空行、内部键全透传）。
func TestRoundTripByteIdentical(t *testing.T) {
	src := realSampleUTF16(t)
	d, err := parseINI(src)
	if err != nil {
		t.Fatal(err)
	}
	out := d.bytes()
	if !bytes.Equal(src, out) {
		t.Fatalf("无改动往返变了字节：src %d 字节 out %d 字节", len(src), len(out))
	}
	// 内部键原文还在（INI 自称"请不要手动修改"，归墟只透传不代改）。
	for _, keep := range []string{"Ver=1.52", "WhiteTextOriginal=-1", "OpacityMemory=0,0,0,100;0,0,0,100;0,0,0,100"} {
		if !bytes.Contains(out, u16le(keep)) {
			t.Fatalf("内部键没透传：%s", keep)
		}
	}
}

// TestSetConfigPreservesUnknownAndAppends：改已知键只动那些行；文件里多出来的
// 未知键、注释原样保留；盘上没有的已知键按样本顺序补进 [Settings] 段尾
// （下一段头之前）；再读回来值一致，重复读写幂等。
func TestSetConfigPreservesUnknownAndAppends(t *testing.T) {
	src := "\xEF\xBB\xBF[Version]\r\nVer=1.52\r\n\r\n[Settings]\r\n# 注释行\r\nMode=3\r\nGhostKey=保留我\r\n\r\n[Else]\r\nMode=不该动\r\n"
	d, err := parseINI([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if c := d.config(); c.Mode != 3 {
		t.Fatalf("[Settings] 段外的同名键混进来了：Mode=%d", c.Mode)
	}
	c := d.config()
	c.Mode = 1
	c.Opacity = 55
	d.setConfig(c)
	out := string(d.bytes())
	if !strings.Contains(out, "GhostKey=保留我") {
		t.Fatal("未知键被丢了")
	}
	if !strings.Contains(out, "# 注释行") {
		t.Fatal("注释被丢了")
	}
	if !strings.Contains(out, "[Else]\r\nMode=不该动") {
		t.Fatal("别的段被改了")
	}
	// 补的键必须落在 [Settings] 内、[Else] 之前。
	iOpacity := strings.Index(out, "Opacity=55")
	iElse := strings.Index(out, "[Else]")
	if iOpacity < 0 || iElse < 0 || iOpacity > iElse {
		t.Fatalf("缺键补位补错了地方：Opacity@%d Else@%d", iOpacity, iElse)
	}
	// 读回一致 + 二次写幂等。
	if got := d.config(); got.Mode != 1 || got.Opacity != 55 {
		t.Fatalf("改写后读回不一致： %+v", got)
	}
	once := d.bytes()
	d2, err := parseINI(once)
	if err != nil {
		t.Fatal(err)
	}
	d2.setConfig(d2.config())
	if !bytes.Equal(once, d2.bytes()) {
		t.Fatal("第二次读写不再幂等")
	}
}

// TestParseGarbageDoesNotBlowUp：坏行（无等号、空键、非数字值）不炸、回落默认；
// UTF-16 长度不齐如实报错；UTF-8/LF 形状也认。
func TestParseGarbageDoesNotBlowUp(t *testing.T) {
	d, err := parseINI([]byte("=\n无等号行\n[Settings]\nMode=abc\nOpacity=很多\nColor=不是颜色\nLog=2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c := d.config(); c != DefaultConfig() {
		t.Fatalf("坏值没回落默认： %+v", c)
	}
	if _, err := parseINI([]byte{0xFF, 0xFE, 0x41, 0x00, 0x42}); err == nil {
		t.Fatal("UTF-16 长度不齐却装成功")
	}
	// UTF-8 无 BOM、LF 换行也认。
	d2, err := parseINI([]byte("[Settings]\nMode=4\n"))
	if err != nil || d2.config().Mode != 4 {
		t.Fatalf("UTF-8/LF 文件读不动：err=%v", err)
	}
	if d2.nl != "\n" {
		t.Fatalf("换行判定错了：%q", d2.nl)
	}
}

// TestWriteConfigRoundtripFiles 管到盘上：缺文件回落默认；写入产物是真
// UTF-16；已有文件的未知键经 WriteConfig 存活；一字不差时不重写（mtime 不动）。
func TestWriteConfigRoundtripFiles(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	if err := os.MkdirAll(Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	// 缺文件 → 默认，不算错。
	if c, err := m.ReadConfig(); err != nil || c != DefaultConfig() {
		t.Fatalf("缺文件没回落默认： %+v err=%v", c, err)
	}
	// 盘上放一份带未知键的"软件写过的"文件。
	mixed := append(realSampleUTF16(t), u16le("GuixuNote=勿删\r\n")...)
	if err := os.WriteFile(IniPath(root), mixed, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := m.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	c.Mode = 3
	c.Color = "#ff8800" // 小写也收，落盘规整为大写
	if err := m.WriteConfig(c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(IniPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		t.Fatal("写回的不再是 UTF-16 LE + BOM")
	}
	if !bytes.Contains(data, u16le("GuixuNote=勿删")) {
		t.Fatal("未知键在写回时被丢了")
	}
	if !bytes.Contains(data, u16le("Mode=3")) || !bytes.Contains(data, u16le("Color=#FF8800")) {
		t.Fatal("改动没落盘")
	}
	back, err := m.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if back.Mode != 3 || back.Color != "#FF8800" {
		t.Fatalf("写回再读不一致： %+v", back)
	}
	// 幂等：同配置再写，mtime 与字节都不动。
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(IniPath(root), old, old); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteConfig(back); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(IniPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatal("一字不差却还是重写了文件")
	}
	entries, err := os.ReadDir(Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".writing") {
			t.Fatalf("临时文件残留：%s", e.Name())
		}
	}
}

// TestEnsureINISeedsOnlyWhenAbsent：Start 前的配置备置只补空缺、不碰已有文件。
func TestEnsureINISeedsOnlyWhenAbsent(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	if err := m.ensureINI(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(IniPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || !bytes.Contains(data, u16le("Mode=0")) {
		t.Fatal("出厂配置没按样本形状落盘")
	}
	// 已有文件（哪怕被手改得看不懂）也不许覆盖。
	tampered := []byte("随手写的文本")
	if err := os.WriteFile(IniPath(root), tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.ensureINI(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(IniPath(root)); err != nil || !bytes.Equal(data, tampered) {
		t.Fatal("ensureINI 越权改了已有配置")
	}
}

// TestApplyConfig：没在跑只写文件并如实说"下次启动生效"；在跑则停→启，
// 全程走桩、只碰 t.TempDir()。
func TestApplyConfig(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{}
	m := f.manager(root)
	c := DefaultConfig()
	c.Mode = 1
	st, err := m.ApplyConfig(c)
	if err != nil || st.Note != "配置已写入；当前未在运行，下次启动生效" {
		t.Fatalf("未运行时的应用结果不如实：%+v err=%v", st, err)
	}
	if got, err := m.ReadConfig(); err != nil || got.Mode != 1 {
		t.Fatalf("配置没落盘： %+v err=%v", got, err)
	}
	f.pids = []uint32{4242}
	st, err = m.ApplyConfig(c)
	if err != nil || !st.Running || st.Note != "配置已写入，已重启生效" {
		t.Fatalf("重启链不如实：%+v err=%v", st, err)
	}
	if len(f.stopped) != 1 || f.stopped[0] != 4242 {
		t.Fatalf("没停旧实例： %v", f.stopped)
	}
	if len(f.started) != 1 {
		t.Fatalf("没起新实例： %v", f.started)
	}
	// 停不干净就不许重启，且错误里说清配置已写入。
	f2 := &fakeOps{pids: []uint32{9}, stopKeeps: true}
	if _, err := f2.manager(root).ApplyConfig(c); err == nil || !strings.Contains(err.Error(), "没停干净") {
		t.Fatalf("停不干净被粉饰了：%v", err)
	}
}

// TestValidate 表驱动钉死校验边界（口径 = 实测 INI 注释：Opacity 是 0-100）。
func TestValidate(t *testing.T) {
	good := DefaultConfig()
	for _, bad := range []struct {
		name string
		mut  func(*Config)
	}{
		{"模式越界", func(c *Config) { c.Mode = 5 }},
		{"模式负值", func(c *Config) { c.Mode = -1 }},
		{"最大化模式越界", func(c *Config) { c.MaximizedMode = 5 }},
		{"透明度负值", func(c *Config) { c.Opacity = -1 }},
		{"透明度上限外", func(c *Config) { c.Opacity = 101 }},
		{"底色缺#", func(c *Config) { c.Color = "000000" }},
		{"底色短", func(c *Config) { c.Color = "#FFF" }},
		{"托盘透明度", func(c *Config) { c.TrayOpacity = 200 }},
		{"面板外观越界", func(c *Config) { c.PanelOverWindow = 4 }},
	} {
		c := good
		bad.mut(&c)
		if err := Validate(c); err == nil {
			t.Fatalf("%s 没被拦下", bad.name)
		}
	}
	if err := Validate(good); err != nil {
		t.Fatalf("出厂默认自认非法：%v", err)
	}
}

// TestModeOptionsMatchSample 把下拉档位与 INI 注释表钉在一起。
func TestModeOptionsMatchSample(t *testing.T) {
	opts := ModeOptions()
	if len(opts) != 5 {
		t.Fatalf("档位数量变了：%v", opts)
	}
	for i, w := range []string{"全透明", "模糊", "亚克力", "纯色", "系统默认"} {
		if opts[i].Value != i || opts[i].Label != w {
			t.Fatalf("第 %d 档不对：%+v want %s", i, opts[i], w)
		}
	}
	if OpacityText(60) != "60%" {
		t.Fatal("透明度文案换算不对")
	}
}
