//go:build windows

package procexec

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 测试口径：确定性、可断网跑、**不留孤儿进程**。
// 夹具用**直接起 ping.exe**（`-n 30 127.0.0.1`）而不是 `cmd.exe /c ping ...`：
// 包一层 cmd 会留一个孙进程 —— 查杀掉的是 cmd，ping 会活到自然结束（实测确实
// 在系统里留下了两个 PING.EXE 残影）。测试要能自己收干净，才配谈"不留孤儿"。
// 打到环回地址不需要网络；30 次发包给出足够长的窗口做探活与查杀断言。

// findPing 定位系统 ping.exe（测试夹具不算"产品代码里的软件名"）。
func findPing(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("ping.exe"); err == nil {
		return p
	}
	p := filepath.Join(os.Getenv("SystemRoot"), "System32", "ping.exe")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("找不到 ping.exe：%v", err)
	}
	return p
}

// hardKillIgnoreGone 是清理兜底：无条件尝试 TerminateProcess，
// "开不到/已结束"都当已退出忽略——目标只有一个：**不许留孤儿**。
func hardKillIgnoreGone(pid uint32) {
	if pid == 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.TerminateProcess(h, 1)
}

// startLongRunning 起一个 30 秒量级的无窗后台进程并登记无条件清理。
func startLongRunning(t *testing.T) *Handle {
	t.Helper()
	h, err := Start(findPing(t), Options{Args: []string{"-n", "30", "127.0.0.1"}})
	if err != nil {
		t.Fatalf("Start 失败：%v", err)
	}
	t.Cleanup(func() { hardKillIgnoreGone(h.PID) })
	if h.PID == 0 {
		t.Fatal("CreateProcess 路径必须拿到真 PID，拿到 0 说明 Start 在撒谎")
	}
	return h
}

// —— 主场景：Start → Alive → 优雅（如实报无从下手）→ 强杀（确认退出）——

func TestStartAliveStopLifecycle(t *testing.T) {
	h := startLongRunning(t)

	if h.PID == uint32(os.Getpid()) {
		t.Fatal("Start 返回的 PID 是本测试进程，错到根上了")
	}
	if h.ExePath == "" {
		t.Fatal("ExePath 不应为空")
	}
	if !strings.EqualFold(filepath.Base(h.ExePath), "ping.exe") {
		t.Errorf("登记的镜像基名应为 ping.exe，实际 %q", h.ExePath)
	}
	if !Alive(h.PID) {
		t.Fatal("刚起即判活为假 —— Start 成功是谎报")
	}

	// 优雅路径对无窗后台进程：必须如实说"无从下手"，**不许谎报已关**。
	res, err := Stop(h.PID, false, 300*time.Millisecond)
	if err != nil {
		t.Errorf("无窗进程的优雅路径应返回 NoWindowToAsk 而非错误，got err=%v", err)
	}
	if res != NoWindowToAsk {
		t.Fatalf("期望 NoWindowToAsk，实际 %v（关不掉却报成功即假成功）", res)
	}
	if !Alive(h.PID) {
		t.Fatal("报了\"无从下手\"进程却没了 —— 结果与事实对不上")
	}

	// 强杀路径（force=true 代表上层已按红线 A4 确认）：Killed 且随后判活为假。
	res, err = Stop(h.PID, true, 5*time.Second)
	if err != nil {
		t.Fatalf("强杀路径不应报错：%v", err)
	}
	if res != Killed {
		t.Fatalf("期望 Killed，实际 %v", res)
	}
	if Alive(h.PID) {
		t.Error("Killed 之后 Alive 仍为真 —— 强杀确认是谎报")
	}

	// 幂等：重复 Stop 说"已退"，不报错、不 panic。
	res, err = Stop(h.PID, true, time.Second)
	if err != nil || res != ClosedGracefully {
		t.Errorf("重复 Stop 应返回 (ClosedGracefully, nil)，实际 (%v, %v)", res, err)
	}
}

// —— Handle.Stop：PID 复用复核（宁可停不掉，不可杀错人）——

func TestHandleStopRejectsRecycledPID(t *testing.T) {
	h := startLongRunning(t)

	// 伪造一个"号对、镜像不对"的句柄：模拟 PID 已被回收复用。
	ghost := &Handle{
		PID:     h.PID,
		ExePath: filepath.Join(t.TempDir(), "guixu-ghost-2f6a.exe"),
	}
	res, err := ghost.Stop(false, time.Second)
	if !errors.Is(err, ErrPIDRecycled) {
		t.Fatalf("镜像对不上应报 ErrPIDRecycled，实际 %v", err)
	}
	if res != StillAlive {
		t.Errorf("拒停时结果应为 StillAlive，实际 %v", res)
	}
	if !Alive(h.PID) {
		t.Error("拒停分支不该碰进程，它却没了")
	}
}

func TestHandleStopRejectsNoPID(t *testing.T) {
	// 提权路径没拿到号的句柄：如实拒办，不许拿别的进程凑数。
	res, err := (&Handle{PID: 0, ExePath: `C:\somewhere\x.exe`}).Stop(true, time.Second)
	if !errors.Is(err, ErrNoPID) {
		t.Fatalf("应报 ErrNoPID，实际 %v", err)
	}
	if res != StillAlive {
		t.Errorf("无号句柄的结果应为 StillAlive（没做成任何事），实际 %v", res)
	}
}

// —— 失败路径：报错、不 panic、不起进程、不编原因 ——

func TestStartMissingExe(t *testing.T) {
	h, err := Start(`C:\guixu\no-such-exe-2f6a.exe`, Options{})
	if err == nil {
		hardKillIgnoreGone(h.PID)
		t.Fatal("不存在的路径竟报启动成功")
	}
	if h != nil {
		t.Error("失败路径不该交回句柄")
	}
	if !errors.Is(err, ErrExecutableNotFound) {
		t.Errorf("应认出 ErrExecutableNotFound（错误码 2/3），实际：%v", err)
	}
}

func TestStartInvalidWorkDir(t *testing.T) {
	_, err := Start(findPing(t), Options{
		WorkDir: filepath.Join(t.TempDir(), "no-such-sub-2f6a"),
		Args:    []string{"-n", "1", "127.0.0.1"},
	})
	if err == nil {
		t.Fatal("工作目录不存在竟报启动成功")
	}
	if !errors.Is(err, ErrWorkDirInvalid) {
		t.Errorf("应认出 ErrWorkDirInvalid（错误码 267），实际：%v", err)
	}
}

func TestStartEmptyExePath(t *testing.T) {
	if _, err := Start("   ", Options{}); err == nil {
		t.Fatal("空路径必须报错")
	}
}

func TestStopZeroPidNoPanic(t *testing.T) {
	res, err := Stop(0, true, time.Second)
	if err == nil {
		t.Fatal("PID 0 不是可停对象，必须报错而不是静默")
	}
	if res != StillAlive {
		t.Errorf("PID 0 的结局应是 StillAlive，实际 %v", res)
	}
}

func TestHandleNilStopNoPanic(t *testing.T) {
	var h *Handle
	if _, err := h.Stop(false, time.Second); err == nil {
		t.Fatal("空句柄必须报错")
	}
	if h.Alive() {
		t.Error("空句柄不应判活")
	}
}

// —— 纯函数：错误码→哨兵映射（提权被拒不弹真 UAC，只能这样钉死）——

func TestMapStartErr(t *testing.T) {
	if err := mapStartErr(windows.Errno(1223)); !errors.Is(err, ErrElevationDeclined) {
		t.Errorf("1223 应映射 ErrElevationDeclined，实际 %v", err)
	}
	if err := mapStartErr(windows.Errno(1223)); errors.Is(err, ErrElevationRequired) {
		t.Error("1223（人点了否）与 740（清单要管理员）混淆了")
	}
	if err := mapStartErr(windows.ERROR_ELEVATION_REQUIRED); !errors.Is(err, ErrElevationRequired) {
		t.Errorf("740 应映射 ErrElevationRequired，实际 %v", err)
	}
	if err := mapStartErr(windows.ERROR_ELEVATION_REQUIRED); errors.Is(err, ErrElevationDeclined) {
		t.Error("740 不许折成\"用户拒绝\"——那是替用户编决定")
	}
	if err := mapStartErr(windows.ERROR_FILE_NOT_FOUND); !errors.Is(err, ErrExecutableNotFound) {
		t.Errorf("2 应映射 ErrExecutableNotFound，实际 %v", err)
	}
	if err := mapStartErr(windows.ERROR_PATH_NOT_FOUND); !errors.Is(err, ErrExecutableNotFound) {
		t.Errorf("3 应映射 ErrExecutableNotFound，实际 %v", err)
	}
	if err := mapStartErr(windows.ERROR_ACCESS_DENIED); !errors.Is(err, ErrAccessDenied) {
		t.Errorf("5 应映射 ErrAccessDenied，实际 %v", err)
	}
	if err := mapStartErr(windows.ERROR_DIRECTORY); !errors.Is(err, ErrWorkDirInvalid) {
		t.Errorf("267 应映射 ErrWorkDirInvalid，实际 %v", err)
	}
	if err := mapStartErr(windows.Errno(87)); err != nil {
		t.Errorf("认不出的错误码必须返回 nil 交给调用方保留原样，不许编原因，实际 %v", err)
	}
}

// —— 纯函数：命令行引号（MSVCRT / CommandLineToArgvW 逆运算）——

func TestQuoteArg(t *testing.T) {
	cases := []struct{ in, want string }{
		{`plain`, `plain`},
		{``, `""`},
		{`a b`, `"a b"`},
		{`a"b`, `"a\"b"`},
		{`C:\dir\`, `C:\dir\`},         // 无特殊字符：原样
		{`C:\dir x\`, `"C:\dir x\\"`},  // 尾反斜杠必须翻倍，防止 \" 吞引号
		{`a\"b`, `"a\\\"b"`},           // 引号前反斜杠串：翻倍再加一
		{"tab\there", "\"tab\there\""}, // 制表符也触发加引
	}
	for _, c := range cases {
		if got := quoteArg(c.in); got != c.want {
			t.Errorf("quoteArg(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBuildCommandLine(t *testing.T) {
	got := buildCommandLine(`C:\Program Files\x\a.exe`, []string{"-m", "dir with space", `say "hi"`})
	want := `"C:\Program Files\x\a.exe" -m "dir with space" "say \"hi\""`
	if got != want {
		t.Errorf("buildCommandLine =\n%s\n期望\n%s", got, want)
	}
	if got := buildCommandLine(`a.exe`, nil); got != "a.exe" {
		t.Errorf("无参数时不应有多余空格：%q", got)
	}
}

func TestBuildParameters(t *testing.T) {
	// ShellExecuteEx 的 lpParameters **不含 exe 自身**——多拼一段就是给
	// 目标喂了个假参数。
	got := buildParameters([]string{"-v", `C:\a b\c.log`})
	want := `-v "C:\a b\c.log"`
	if got != want {
		t.Errorf("buildParameters = %q, want %q", got, want)
	}
}

// —— SHELLEXECUTEINFOW 镜像布局：错一个偏移就是内存互踩（静默崩/读到垃圾）——

func TestShellExecuteInfoLayout(t *testing.T) {
	wantSize, wantOff := uintptr(112), uintptr(104) // amd64/arm64
	if unsafe.Sizeof(uintptr(0)) == 4 {
		wantSize, wantOff = 60, 56 // 386
	}
	if got := unsafe.Sizeof(shellExecuteInfo{}); got != wantSize {
		t.Errorf("shellExecuteInfo 大小 %d，期望 %d —— 与 C 布局脱节，ShellExecuteEx 会写出界", got, wantSize)
	}
	if got := unsafe.Offsetof(shellExecuteInfo{}.hProcess); got != wantOff {
		t.Errorf("hProcess 偏移 %d，期望 %d", got, wantOff)
	}
}

// —— 平台层纪律：本包不许认识任何具体软件 ——

func TestNoSoftwareNamesHardcoded(t *testing.T) {
	src, err := os.ReadFile("procexec.go")
	if err != nil {
		t.Fatal(err)
	}
	known := []string{"airsnip", "frpc", "flclash", "nanazip", "openidea", "ccswitch"}
	lower := strings.ToLower(string(src))
	for _, k := range known {
		if strings.Contains(lower, k) {
			t.Errorf("procexec 里出现了软件名 %q —— 差异面只许在 spec 包", k)
		}
	}
}
