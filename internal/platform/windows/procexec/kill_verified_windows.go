//go:build windows

package procexec

// KillVerified 是**带指纹复核的强杀**：MCP 等无人值守通道结束外来进程的唯一入口。
//
// 与 Stop(force=true) 的区别在"杀谁"的确证：调用方手里必须有一枚先前查好的
// 身份（procguard.Identity：镜像路径 + 创建时间 ticks）。本函数在**同一个
// 进程句柄的生命周期内**完成"重开句柄 → 核验 → 复查指纹 → TerminateProcess"，
// 核验不过就一个字节都不杀（红线 A4：不可逆动作的确认对象必须是当场事实，
// 不能是隔了一段的旧账）。procguard.Inspect 自带的系统关键进程/会话/属主
// 红线在这里原样生效，通道层绕不过去。

import (
	"fmt"
	"strings"
	"time"

	"guixu/internal/platform/windows/procguard"
	"guixu/internal/platform/windows/procinfo"
)

// KillVerified 复核 pid 当前身份与 want 全等（路径按 Windows 语义大小写不敏感、
// 创建时间 100ns ticks 精确等）后才结束进程。
//
// 语义（wait = 等待退出的耐心，同 Stop）：
//   - 进程已不在 → (ClosedGracefully, nil)——幂等，不冒功也不谎败；
//   - 开不了句柄 / Inspect 红线拒批（系统关键进程、别的会话、自身）→
//     (StillAlive, err)，err 说原因，进程毫发无损；
//   - 指纹与签发时不符（PID 已换人）→ (StillAlive, err) 明确"现场已变"，
//     绝不拿新进程抵旧账；
//   - 复核通过 → TerminateProcess：确认退出 (Killed, nil)，超耐心 (StillAlive, nil)。
func KillVerified(pid uint32, want procguard.Identity, wait time.Duration) (Result, error) {
	if pid == 0 {
		return StillAlive, fmt.Errorf("procexec: PID 0 不是有效进程号，不是可停对象")
	}
	if want.Path == "" || want.Created == 0 {
		return StillAlive, fmt.Errorf("procexec: 指纹不完整（路径或创建时间缺失），拒绝查杀 PID %d", pid)
	}
	if wait < 0 {
		wait = 0
	}
	h, err := procguard.OpenTerminate(pid)
	if err != nil {
		if !procinfo.IsAlive(pid) {
			return ClosedGracefully, nil // 已经不在了：意图满足，不是本手杀掉的
		}
		return StillAlive, fmt.Errorf("打不开 PID %d 的终止句柄（进程可能存在但权限/保护不允许）：%w", pid, err)
	}
	defer h.Close()
	// Inspect 先跑：它给身份，也替平台红线（系统关键进程、会话、属主）把关；
	// 不合格者 err 非空，一个字节都不会动。
	now, err := h.Inspect(pid)
	if err != nil {
		return StillAlive, fmt.Errorf("拒绝查杀 PID %d：%w", pid, err)
	}
	if !strings.EqualFold(now.Path, want.Path) || now.Created != want.Created {
		return StillAlive, fmt.Errorf("PID %d 的进程身份已变化（签发时 %s，现在 %s），中止查杀", pid, want.Path, now.Path)
	}
	if err := h.Terminate(); err != nil {
		if !procinfo.IsAlive(pid) {
			return ClosedGracefully, nil // 竞争窗口：它自己先退了
		}
		return StillAlive, fmt.Errorf("TerminateProcess 未能结束 PID %d：%w", pid, err)
	}
	if pollGone(pid, wait) {
		return Killed, nil
	}
	return StillAlive, nil
}
