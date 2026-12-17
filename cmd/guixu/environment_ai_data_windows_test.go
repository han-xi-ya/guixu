package main

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/aidata"
)

type aiDataTestReply struct {
	report aidata.Report
	err    error
}

type aiDataTestScan struct {
	id    string
	reply chan aiDataTestReply
}

func newAIDataTestFrame(t *testing.T, open func(string), ids ...string) (envFrame, <-chan aiDataTestScan) {
	t.Helper()
	inv := new(app.Invalidator)
	scans := make(chan aiDataTestScan, 3)
	cards := aiDataCards(inv, func(ctx context.Context, id string) (aidata.Report, error) {
		reply := make(chan aiDataTestReply, 1)
		select {
		case scans <- aiDataTestScan{id, reply}:
		case <-ctx.Done():
			return aidata.Report{}, ctx.Err()
		}
		select {
		case r := <-reply:
			return r.report, r.err
		case <-ctx.Done():
			return aidata.Report{}, ctx.Err()
		case <-t.Context().Done():
			return aidata.Report{}, context.Canceled
		}
	}, open)
	page := ui.NewPage(ui.PageConfig{Invalidator: inv, View: func(c ui.C) {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, id := range ids {
				cards(c.Key(id), id, false)
			}
		})
	}})
	session, err := headless.Open(ui.Configure(page, app.Config{Width: 680, Height: 760}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return envFrame{t: t, d: session.Driver()}, scans
}

func awaitAIDataTestScan(t *testing.T, scans <-chan aiDataTestScan, want string) chan<- aiDataTestReply {
	t.Helper()
	select {
	case got := <-scans:
		if got.id != want {
			t.Fatalf("统计了 %s，预期 %s", got.id, want)
		}
		return got.reply
	case <-time.After(2 * time.Second):
		t.Fatalf("没有开始统计 %s", want)
		return nil
	}
}

func TestEnvironmentAIDataPanelActions(t *testing.T) {
	opened := make(chan string, 1)
	f, scans := newAIDataTestFrame(t, func(path string) { opened <- path }, "codex")
	f.see("数据目录")
	reply := awaitAIDataTestScan(t, scans, "codex")
	f.see("正在统计数据目录")

	root := `C:\用户\测试\.codex`
	file := filepath.Join(root, "config.toml")
	reply <- aiDataTestReply{report: aidata.Report{Rows: []aidata.Row{{Label: "配置", Path: file, Bytes: 2048, Files: 1, Coverage: aidata.ScanLimited}}}}
	f.see(file)
	f.see("≥2.0 KiB")
	f.see("达到扫描上限")
	f.click("复制路径")
	f.see("路径已复制")
	if got := f.d.Clipboard(); got != file {
		t.Fatalf("复制路径 = %q，预期文件路径 %q", got, file)
	}
	f.click("打开目录")
	f.labels()
	select {
	case got := <-opened:
		if got != root {
			t.Fatalf("打开位置 = %q，预期文件所在目录 %q", got, root)
		}
	default:
		t.Fatal("没有请求打开文件所在目录")
	}

	f.click("刷新统计")
	reply = awaitAIDataTestScan(t, scans, "codex")
	reply <- aiDataTestReply{err: &fs.PathError{Op: "stat", Path: "private-child-name", Err: fs.ErrPermission}}
	f.see("部分位置无法访问")
	f.hide("private-child-name")
	f.hide(file)
	f.click("刷新统计")
	reply = awaitAIDataTestScan(t, scans, "codex")
	reply <- aiDataTestReply{}
	f.see("未找到此工具已知的数据目录或文件")
	f.hide("打开目录")
}

func TestEnvironmentAIDataPanelIndependentScans(t *testing.T) {
	opened := make(chan string, 1)
	f, scans := newAIDataTestFrame(t, func(path string) { opened <- path }, "claude", "omp", "git")
	pending := make(map[string]chan aiDataTestReply, 2)
	for range 2 {
		select {
		case scan := <-scans:
			pending[scan.id] = scan.reply
		case <-time.After(2 * time.Second):
			t.Fatal("两个面板未自动开始统计")
		}
	}
	claude, omp := pending["claude"], pending["omp"]
	if claude == nil || omp == nil {
		t.Fatal("统计未按工具独立启动")
	}

	ompRoot := `D:\工具数据\.omp`
	omp <- aiDataTestReply{report: aidata.Report{Rows: []aidata.Row{{Label: "OMP 根目录", Path: ompRoot, Bytes: 1024, Files: 2, IsDir: true, Coverage: aidata.ScanSkippedSpecial}}}}
	f.see("OMP 根目录")
	f.see("已跳过链接或特殊项")
	f.hide("≥1.0 KiB")
	f.see("正在统计数据目录")
	f.click("打开目录")
	f.labels()
	select {
	case got := <-opened:
		if got != ompRoot {
			t.Fatalf("打开位置 = %q，预期目录本身 %q", got, ompRoot)
		}
	default:
		t.Fatal("没有请求打开目录")
	}

	claude <- aiDataTestReply{report: aidata.Report{Rows: []aidata.Row{{Label: "Claude 根目录", Path: `C:\用户\测试\.claude`, IsDir: true}}}}
	f.see("Claude 根目录")
	f.see("OMP 根目录")
	select {
	case unexpected := <-scans:
		t.Fatalf("不应启动额外统计：%s", unexpected.id)
	default:
	}
}

func TestEnvironmentAIDataCleanupBadge(t *testing.T) {
	f, scans := newAIDataTestFrame(t, nil, "codex")
	f.see("数据目录一览")
	reply := awaitAIDataTestScan(t, scans, "codex")
	root := `C:\test\.codex`
	rows := []aidata.Row{
		{Path: root, Label: "当前数据目录", IsDir: true, Files: 3},
		{Path: filepath.Join(root, "sessions"), Label: "会话", IsDir: true, Files: 1},
		{Path: filepath.Join(root, "log"), Label: "日志", IsDir: true, Files: 1, CleanupCandidate: true, Coverage: aidata.ScanSkippedSpecial},
		{Path: filepath.Join(root, "cache"), Label: "缓存", IsDir: true, CleanupCandidate: true},
	}
	reply <- aiDataTestReply{report: aidata.Report{Rows: rows}}
	f.see("已跳过链接或特殊项")
	countBadges := func() int {
		f.labels()
		n := 0
		for _, label := range f.d.Snapshot().Labels {
			if label.Value == "推荐清理" {
				n++
			}
		}
		return n
	}
	if n := countBadges(); n != 0 {
		t.Fatalf("空目录、会话和含跳过项的日志不应推荐清理，实得 %d 个标记", n)
	}
	f.click("刷新统计")
	reply = awaitAIDataTestScan(t, scans, "codex")
	updated := append([]aidata.Row(nil), rows...)
	updated[3].Files = 1
	reply <- aiDataTestReply{report: aidata.Report{Rows: updated}}
	deadline := time.Now().Add(2 * time.Second)
	for countBadges() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("刷新后应只推荐清理有文件且完整统计的缓存")
		}
		time.Sleep(time.Millisecond)
	}
}
