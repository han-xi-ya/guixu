//go:build windows

package procexec

import (
	"os"
	"strings"
	"testing"
	"time"

	"guixu/internal/platform/windows/procguard"
)

// TestKillVerifiedRefusesBeforeTouching 钉住"复核不过就一个字节都不杀"：
// 三种不合格输入都必须以错误收场，且不伤及任何进程。
func TestKillVerifiedRefusesBeforeTouching(t *testing.T) {
	tests := []struct {
		name string
		pid  uint32
		want procguard.Identity
		err  string
	}{
		{"PID 0 不是进程", 0, procguard.Identity{Path: `C:\x.exe`, Created: 1}, "不是有效进程号"},
		{"指纹不完整直接拒", uint32(os.Getpid()), procguard.Identity{}, "指纹不完整"},
		// pid 4 在多数机器上连句柄都开不了（错误文案是"打不开"），admin 下才走到
		// Inspect 红线（"拒绝查杀"）——两档共有的是句柄号本身，断言到它即可。
		{"系统核心进程拒杀", 4, procguard.Identity{Path: `C:\Windows\System32\ntoskrnl.exe`, Created: 1}, "PID 4"},
		{"自身进程拒杀", uint32(os.Getpid()), procguard.Identity{Path: `C:\fake\path.exe`, Created: 12345}, "拒绝查杀"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := KillVerified(tc.pid, tc.want, 100*time.Millisecond)
			if err == nil {
				t.Fatalf("期望拒杀，got res=%v err=nil", res)
			}
			if !strings.Contains(err.Error(), tc.err) {
				t.Errorf("错误文案不含 %q：%v", tc.err, err)
			}
			if res != StillAlive {
				t.Errorf("拒杀时状态应为 StillAlive，got %v", res)
			}
		})
	}
}

// TestKillVerifiedGoneIsIdempotent 目标进程已不在：意图已满足，报 ClosedGracefully 而非谎败。
func TestKillVerifiedGoneIsIdempotent(t *testing.T) {
	// 用一个必然不存在的号（进程表 4 字节域内取高段冷号）。
	const ghost = uint32(0xFFFF)
	res, err := KillVerified(ghost, procguard.Identity{Path: `C:\ghost\gone.exe`, Created: 1}, 0)
	if err != nil {
		// 开不了句柄且 IsAlive 判定异常时也接受错误路径，但不得谎报 Killed。
		if res == Killed {
			t.Fatalf("没杀成却报 Killed：%v / %v", res, err)
		}
		return
	}
	if res != ClosedGracefully {
		t.Errorf("已不存在的进程应折成 ClosedGracefully，got %v", res)
	}
}
