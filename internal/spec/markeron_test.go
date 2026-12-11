package spec

import "testing"

// MarkerOn 的判据：把上游形状与三条红线的数据落点钉死，
// 防止后来人把「推算位」洗成「实测位」、或把便携标记锚点改丢。

func TestMarkeronSpecRegistered(t *testing.T) {
	s, ok := Get("markeron")
	if !ok {
		t.Fatal("markeron 的 spec 没有登记到目录单源")
	}
	if err := Validate(s); err != nil {
		t.Fatalf("Validate 不过：%v", err)
	}
	if c := CatalogFor("markeron"); len(c) != 1 || c[0].NameCN != s.NameCN || c[0].Category != s.Category {
		t.Errorf("目录条目与 spec 本体不同步：%+v", c)
	}
}

func TestMarkeronSpecFacts(t *testing.T) {
	s, ok := Get("markeron")
	if !ok {
		t.Fatal("markeron 未登记")
	}
	if s.Source.Kind != "Github" || s.Source.Owner != "ifer47" || s.Source.Name != "markeron" {
		t.Errorf("来源不对：%+v", s.Source)
	}
	// 资产名 MarkerOn_2.46.0_x64_portable.zip 的形状（旧实现downloader.go:116-129 实证）。
	if s.Asset.Pattern != "MarkerOn_{version}_x64_portable.zip" || s.Asset.Kind != "zip" {
		t.Errorf("资产规则不对：%+v", s.Asset)
	}
	// 便携锚点：exe 与 0 字节 markeron.portable 同目录成对（旧实现manager.go:22-23）。
	if s.Layout.Anchor != "MarkerOn.exe" || !s.Layout.AnchorAtRoot {
		t.Errorf("锚点形状不对：%+v", s.Layout)
	}
	if len(s.Layout.Required) != 1 || s.Layout.Required[0] != "markeron.portable" {
		t.Errorf("便携标记没进落位必需文件：%v", s.Layout.Required)
	}
	if s.Layout.TreePrefix != "markeron" {
		t.Errorf("版本树前缀不对：%q", s.Layout.TreePrefix)
	}
	// 红线：只装带官方 SHA-256 的包；标签只认纯三段 semver。
	if !s.Update.RequireOfficialDigest {
		t.Error("require_official_digest 被丢了 —— 无摘要安装的闸门不在这家了")
	}
	if s.Update.TagGlob != "v*.*.*" {
		t.Errorf("标签过滤不对：%q", s.Update.TagGlob)
	}
	// 信使形状：Tauri 单实例（旧实现prober.go:8 mutex 名），投递=再拉一个同路径实例。
	if s.Process.Exe != "MarkerOn.exe" {
		t.Errorf("进程 exe 不对：%q", s.Process.Exe)
	}
	if s.Process.Mutex != "com.markeron.app-sim" || s.Process.Messenger != "secondInstance" {
		t.Errorf("单实例/信使声明不对：%+v", s.Process)
	}
	// 外部实例接手切换是实证（旧实现service.go:327）⇒ 引擎只能唤、不能替机主杀。
	if !s.Quirks.ExternalInstances {
		t.Error("外部实例可接手这一位丢了 —— 会被折成\"归墟没在跑就是没在跑\"")
	}
	// 红线：这家没有 open_window 类可编程动作，也不声明唤窗判据。
	if len(s.Actions) != 0 {
		t.Errorf("markeron 不该声明可编程动作（切换标注不是 WM_COMMAND 表）：%+v", s.Actions)
	}
	if s.Process.WindowClass != "" || s.Process.WindowTitleLike != "" {
		t.Errorf("没实证过的唤窗判据不许填：%+v", s.Process)
	}
	if s.Process.QuitPipePrefix != "" || s.Process.QuitPipeLine != "" {
		t.Errorf("MarkerOn 没有优雅退出通道，退出管道声明是编的：%+v", s.Process)
	}
}
