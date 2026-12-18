//go:build windows

// Package msgwin 是"隐藏消息窗"这一 Win32 形态的收口层。
//
// 有没有软件在这里面？**没有** —— 本包只认类名与消息号，
// 具体哪家软件用哪个类名、哪个命令号，全在 internal/spec 的数据里。
// 这是 platform 层的基本纪律（syscall 收口在这里，差异不在这里）。
//
// 为什么值得单独一层：旧实现在这上面踩过两个真坑，都必须一次做对 ——
//  1. **回调槽泄漏**：syscall.NewCallback 池上限 2000 槽、永不回收。
//     每次枚举都现场造闭包 ⇒ 常驻托盘应用千余次探测后硬崩
//     `fatal error: too many callback functions`（不可 recover）。
//     ⇒ 本包只有一个**包级静态回调**，用 sync.Map + 序号传上下文。
//  2. **sync.Map 键类型**：曾以 uint64 存、以 uintptr 取，Load 恒 miss ⇒
//     首窗即停止枚举，所有"在窗探测"静默失效，而旧判据恰好 skip 掉。
//     ⇒ 键统一 uintptr。
package msgwin

import (
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	modUser32 = syscall.NewLazyDLL("user32.dll")

	procEnumWindows    = modUser32.NewProc("EnumWindows")
	procGetWindowPID   = modUser32.NewProc("GetWindowThreadProcessId")
	procGetClassName   = modUser32.NewProc("GetClassNameW")
	procPostMessage    = modUser32.NewProc("PostMessageW")
	procIsVisible      = modUser32.NewProc("IsWindowVisible")
	procGetTitleLen    = modUser32.NewProc("GetWindowTextLengthW")
	procIsIconic       = modUser32.NewProc("IsIconic")
	procShowWindow     = modUser32.NewProc("ShowWindow")
	procSetForeground  = modUser32.NewProc("SetForegroundWindow")
	procSendMsgTimeout = modUser32.NewProc("SendMessageTimeoutW")
)

// Win32 标准消息号与 ShowWindow 命令。
const (
	WMCommand = 0x0111
	WMClose   = 0x0010

	swRestore  = 9
	swShow     = 5
	postFailed = 0
)

// BroadcastEnvironment 通知全体顶层窗口"环境变量已变"
// （HWND_BROADCAST · WM_SETTINGCHANGE · "Environment"）。
// 逐窗 150ms 超时（SMTO_ABORTIFHUNG），卡死的窗口拖不住广播。
func BroadcastEnvironment() error {
	name, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return err
	}
	var result uintptr
	ret, _, err := procSendMsgTimeout.Call(0xFFFF, 0x001A, 0, uintptr(unsafe.Pointer(name)), 0x0002, 150, uintptr(unsafe.Pointer(&result)))
	if ret == 0 {
		return err
	}
	return nil
}

// enumCtx 是一次枚举的上下文。
type enumCtx struct {
	visit func(hwnd uintptr, pid uint32) bool
}

var (
	ctxSeq atomic.Uint64
	ctxMap sync.Map // uintptr → *enumCtx
)

// enumProc 包级唯一回调，**绝不在调用点造闭包**。
var enumProc = syscall.NewCallback(func(hwnd, lParam uintptr) uintptr {
	v, ok := ctxMap.Load(lParam)
	if !ok {
		return 0 // 未知/已回收的上下文：立即停，宁可不服务不乱调
	}
	ctx := v.(*enumCtx)
	var pid uint32
	if r, _, _ := procGetWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid))); r == 0 {
		return 1 // 拿不到属主的窗跳过，继续枚举
	}
	if !ctx.visit(hwnd, pid) {
		return 0
	}
	return 1
})

// EnumTopWindows 枚举顶层窗；visit 返 false 提前停止。同步执行。
func EnumTopWindows(visit func(hwnd uintptr, pid uint32) bool) {
	id := uintptr(ctxSeq.Add(1))
	ctxMap.Store(id, &enumCtx{visit: visit})
	defer ctxMap.Delete(id)
	procEnumWindows.Call(enumProc, id)
}

// FindByClass 按窗口类名找顶层窗。
//
// pid==0 不限属主 —— **外部实例**场景必须这样：
// 机主自己双击起的那个实例同样要能投命令（spec 的 ExternalInstances 位）。
func FindByClass(class string, pid uint32) uintptr {
	var hit uintptr
	EnumTopWindows(func(hwnd uintptr, owner uint32) bool {
		if pid != 0 && owner != pid {
			return true
		}
		if strings.EqualFold(ClassName(hwnd), class) {
			hit = hwnd
			return false
		}
		return true
	})
	return hit
}

// PostOwned checks the window owner again immediately before queueing.
func PostOwned(hwnd uintptr, pid, message uint32, param uintptr) bool {
	var owner uint32
	procGetWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	return pid != 0 && owner == pid && Post(hwnd, message, param)
}

// ClassName 取窗口类名，失败返回空串（调用方按"不匹配"处理）。
func ClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// WaitForClass 在 timeout 内轮询类名窗，返回 hwnd（超时 0）。
//
// 冷启动 spawn 成功 ≠ 窗口已注册，投给还不存在的窗等于什么都没做。
func WaitForClass(class string, pid uint32, timeout time.Duration) uintptr {
	deadline := time.Now().Add(timeout)
	for {
		if hwnd := FindByClass(class, pid); hwnd != 0 {
			return hwnd
		}
		if !time.Now().Before(deadline) {
			return 0
		}
		time.Sleep(80 * time.Millisecond)
	}
}

// Post 向窗口投递消息。**返回 true 只证明消息入队**，
// UIPI 丢弃、上游改版吞掉命令都照样 true —— 调用方必须以复探为准。
func Post(hwnd uintptr, msg uint32, wParam uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procPostMessage.Call(hwnd, uintptr(msg), wParam, 0)
	return r != postFailed
}

// Focus 把窗口唤到前台：可见 + 有标题才算可聚焦，最小化要先恢复。
// 借权置前三件套（AttachThreadInput 等）不在这里做 —— 那属于另一个语义，
// 本包只做"尽力置前"，成不成由调用方从返回值如实上报。
func Focus(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if v, _, _ := procIsVisible.Call(hwnd); v == 0 {
		return false
	}
	if n, _, _ := procGetTitleLen.Call(hwnd); n == 0 {
		return false
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	r, _, _ := procSetForeground.Call(hwnd)
	return r != 0
}

// FindByPID 找某 PID 的第一个可聚焦顶层窗（可见且有标题）。
func FindByPID(pid uint32) uintptr {
	if pid == 0 {
		return 0
	}
	var hit uintptr
	EnumTopWindows(func(hwnd uintptr, owner uint32) bool {
		if owner != pid {
			return true
		}
		if v, _, _ := procIsVisible.Call(hwnd); v == 0 {
			return true
		}
		if n, _, _ := procGetTitleLen.Call(hwnd); n == 0 {
			return true
		}
		hit = hwnd
		return false
	})
	return hit
}
