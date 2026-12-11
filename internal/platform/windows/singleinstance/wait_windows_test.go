//go:build windows

package singleinstance

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"guixu/internal/platform/windows/filelock"
)

// AcquireInWait 的三格判据（自更新重启交接的时序基石）：
// 空场秒拿、被占等到放、等不到如实报。
//
// "别的进程占着"在本进程里没法真造（同进程再 Acquire 会被登记表判成自占），
// 所以用**裸句柄**模拟外来占者：直接 CreateMutex + 攥住锁文件——
// 这正是 AcquireIn 第一、二重保险认的两样东西，句柄一放，锁就真的空了。

func holdAsForeign(t *testing.T, dir, name string) (release func()) {
	t.Helper()
	ptr, err := windows.UTF16PtrFromString(qualify(name))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateMutex(nil, false, ptr)
	if err != nil {
		t.Fatalf("模拟外来占者建互斥体失败: %v", err)
	}
	fl, err := filelock.Acquire(filepath.Join(dir, sanitize(name)+".lock"))
	if err != nil {
		windows.CloseHandle(h)
		t.Fatalf("模拟外来占者攥锁文件失败: %v", err)
	}
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		_ = fl.Release()
		windows.CloseHandle(h)
	}
}

func TestAcquireInWaitImmediate(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireInWait(dir, "guixu-wait-immediate", 3*time.Second)
	if err != nil {
		t.Fatalf("空场等待版拿锁失败: %v", err)
	}
	defer l.Release()
}

// 判据：被占 ⇒ 等；占者放锁后拿到（等的那几百毫秒就是交接窗口）。
func TestAcquireInWaitHandoff(t *testing.T) {
	dir := t.TempDir()
	name := "guixu-wait-handoff"
	release := holdAsForeign(t, dir, name)
	start := time.Now()
	go func() {
		time.Sleep(250 * time.Millisecond) // 模拟旧进程"Relaunch 后正在咽气"
		release()
	}()
	l, err := AcquireInWait(dir, name, 5*time.Second)
	if err != nil {
		t.Fatalf("旧锁放掉后等待版没接上: %v", err)
	}
	defer l.Release()
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Errorf("拿得太快（%v），没证明它真等过锁", elapsed)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("等过了头: %v", elapsed)
	}
}

// 判据：等不到 ⇒ 如实报 HeldError（占的是谁查不到也要说清是"被别的占着"），
// 不许静默死循环、也不许折成"拿了一把新锁"。
func TestAcquireInWaitTimeout(t *testing.T) {
	dir := t.TempDir()
	name := "guixu-wait-timeout"
	release := holdAsForeign(t, dir, name)
	defer release()
	start := time.Now()
	l, err := AcquireInWait(dir, name, 400*time.Millisecond)
	if err == nil {
		l.Release()
		t.Fatal("占着不放还等成功了")
	}
	var held *HeldError
	if !errors.As(err, &held) {
		t.Fatalf("错误不是 HeldError: %v", err)
	}
	if held.BySelf {
		t.Error("裸句柄模拟的是外来占者，不该判成自占")
	}
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Errorf("没等满超时就用错误收场: %v", elapsed)
	}
}

// 判据：**自占**（同一进程重复拿）不等待、立即报——等多久都不会有人放。
func TestAcquireInWaitSelfDoesNotSpin(t *testing.T) {
	dir := t.TempDir()
	name := "guixu-wait-self"
	l, err := AcquireIn(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	start := time.Now()
	_, err = AcquireInWait(dir, name, 5*time.Second)
	if !errors.Is(err, ErrHeldBySelf) {
		t.Fatalf("该立即报自占，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("自占还等了 %v，白等", elapsed)
	}
}

// 判据：非法锁名不是"被占"，不进入等待循环（空名立即报错）。
func TestAcquireInWaitRejectsBadName(t *testing.T) {
	dir := t.TempDir()
	if _, err := AcquireInWait(dir, "  ", 2*time.Second); err == nil {
		t.Fatal("空锁名该立即报错")
	}
	if _, err := AcquireInWait("", "guixu-wait-nodir", 2*time.Second); err == nil {
		t.Fatal("空目录该立即报错")
	}
}
