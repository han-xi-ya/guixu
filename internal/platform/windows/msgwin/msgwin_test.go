//go:build windows

package msgwin

import (
	"os"
	"strings"
	"testing"
	"time"
)

// readSelf 读本包源码（判据"不硬编码软件名"的取证来源）。
func readSelf() (string, error) {
	b, err := os.ReadFile("msgwin.go")
	return string(b), err
}

func currentPID() int { return os.Getpid() }

// 平台层的判据必须证明：它只做通用能力，**不认识任何具体软件**。

func TestNoSoftwareNamesHardcoded(t *testing.T) {
	// 包名/类名/命令号都不该出现在这里。
	// 用最粗的字符串检查就够：本包源码里不应有任何已知软件名。
	known := []string{"airsnip", "frpc", "flclash", "nanazip", "openidea", "ccswitch"}
	src, err := readSelf()
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(src)
	for _, k := range known {
		if strings.Contains(lower, k) {
			t.Errorf("msgwin 里硬编码了软件名 %q —— 差异面只许在 spec 包", k)
		}
	}
}

func TestFindByClassMissingIsExplicit(t *testing.T) {
	// 不存在的类名必须返回 0，不许把枚举失败包装成"找到了"。
	if h := FindByClass("guixu-no-such-window-class-2026", 0); h != 0 {
		t.Errorf("不存在的类名返回了 hwnd=%d", h)
	}
}

func TestWaitForClassTimesOut(t *testing.T) {
	start := time.Now()
	if h := WaitForClass("guixu-no-such-window-class-2026", 0, 200*time.Millisecond); h != 0 {
		t.Errorf("不存在的类名超时后仍返回 hwnd=%d", h)
	}
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Errorf("轮询提前返回（%v），没真的等到超时", d)
	}
}

func TestPostRejectsZeroHandle(t *testing.T) {
	// 空句柄不许"投递成功"——那是假成功的源头。
	if Post(0, WMCommand, 1) {
		t.Error("Post(0, ...) 返回了 true")
	}
}

func TestFocusRejectsZeroHandle(t *testing.T) {
	if Focus(0) {
		t.Error("Focus(0) 返回了 true")
	}
}

// TestEnumTopWindowsVisitsSomething 真机自检：这台 Windows 上一定有顶层窗。
// 同时证明静态回调与 sync.Map 上下文传递真的通了（那两个坑都会让 visited=0）。
func TestEnumTopWindowsVisitsSomething(t *testing.T) {
	visited := 0
	EnumTopWindows(func(hwnd uintptr, pid uint32) bool {
		visited++
		return true // 枚举全部
	})
	if visited == 0 {
		t.Error("EnumTopWindows 一个窗都没枚举到 —— 静态回调或 sync.Map 键类型错了")
	}
}

func TestOwnProcessWindowsDiscoverable(t *testing.T) {
	// 用当前 PID 找自己的窗，验证 PID 过滤这条分支通了。
	// 找不到也算过（测试进程可能无窗），但"找到的窗 PID 必须匹配"。
	pid := uint32(currentPID())
	EnumTopWindows(func(hwnd uintptr, owner uint32) bool {
		if owner == pid && hwnd != 0 {
			// 命中自己的窗，类名不能为空
			if ClassName(hwnd) == "" {
				t.Error("自己的窗取不到类名")
			}
			return false
		}
		return true
	})
}
