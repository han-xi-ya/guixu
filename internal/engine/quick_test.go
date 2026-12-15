package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"guixu/internal/spec"
)

// seedRealExe 在落位目录里放一个**真能跑**的无害 exe（系统 whoami），
// 让"带参数启动"这条路径可以被端到端验证，而不是只测报错分支。
func seedRealExe(t *testing.T, root, id, version string) string {
	t.Helper()
	dir := seedLanding(t, root, id, version)
	s, ok := spec.Get(id)
	if !ok {
		t.Fatalf("%s 没登记 spec", id)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(sys, "whoami.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, s.Process.Exe), b, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// 判据：命令行型动作（这家不收 WM_COMMAND）**不需要在场实例**，也不该被
// "先找到消息窗"拦住 —— 它自己会转发/冷启动。
func TestTriggerLaunchArgsNeedsNoInstance(t *testing.T) {
	s, ok := spec.Get("sniplite")
	if !ok {
		t.Fatal("sniplite 没登记")
	}
	a, ok := ActionByVerb(s, s.QuickVerb)
	if !ok || len(a.LaunchArgs) == 0 {
		t.Fatalf("sniplite 的快捷动作应为命令行型：%+v %v", a, ok)
	}
	root := t.TempDir()
	seedRealExe(t, root, "sniplite", "1.0.0")

	// 窗口探测超时压到最小：这条路径压根不该去等窗。
	old := messageWindowWait
	messageWindowWait = 20 * time.Millisecond
	defer func() { messageWindowWait = old }()

	r := (LocalProcess{OwnRoot: root}).Trigger(s, s.QuickVerb, 0)
	if !r.OK() {
		t.Fatalf("已落位的命令行型动作应算发起成功：%s", r.String())
	}
	if r.Outcome != ActionUnprovable {
		t.Fatalf("没有可回读的窗却报 delivered 就是谎报，实际 %s", r.Outcome)
	}
	if !strings.Contains(r.String(), "确认不了") {
		t.Errorf("结果话术该明说无法证实：%s", r.String())
	}
}

// 判据：没落位就如实失败，不许"起了再说"。
func TestTriggerLaunchArgsWithoutLanding(t *testing.T) {
	s, _ := spec.Get("sniplite")
	r := (LocalProcess{OwnRoot: t.TempDir()}).Trigger(s, s.QuickVerb, 0)
	if r.OK() {
		t.Fatalf("没有落位却报成功：%s", r.String())
	}
	if r.Outcome != ActionNotRunning {
		t.Errorf("期望 not-running，实际 %s", r.Outcome)
	}
}

// 判据：WM_COMMAND 型动作在实例不在场时先就地启动；启动也没成时必须说清
// "就地启动也没成"，不许把失败折叠成一句"没在跑"。
func TestTriggerColdStartReportsHonestly(t *testing.T) {
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("airsnip 没登记")
	}
	if s.QuickVerb != "shot" {
		t.Fatalf("airsnip 的快捷动作应为 shot，实际 %q", s.QuickVerb)
	}
	old := messageWindowWait
	messageWindowWait = 20 * time.Millisecond
	defer func() { messageWindowWait = old }()

	r := (LocalProcess{OwnRoot: t.TempDir()}).Trigger(s, "shot", 0)
	if r.OK() {
		t.Fatalf("没落位没实例，不该算成功：%s", r.String())
	}
	if !strings.Contains(r.String(), "就地启动也没成") {
		t.Errorf("冷启动失败必须写明：%s", r.String())
	}
}

// 判据：没声明的动词一律拒绝，与 RunAction 同口径。
func TestTriggerNoSuchAction(t *testing.T) {
	s, _ := spec.Get("airsnip")
	r := (LocalProcess{OwnRoot: t.TempDir()}).Trigger(s, "no-such-verb", 0)
	if r.Outcome != ActionNoSuchAction || r.OK() {
		t.Errorf("期望 no-such-action，实际 %+v", r)
	}
}
