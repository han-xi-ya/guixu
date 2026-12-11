//go:build windows

package singleinstance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 这个包的判据要点（派工时定的四条）：
//  1. 第一次拿到锁成功
//  2. 第二次（模拟另一进程）失败，且错误说清"被谁占着"
//  3. 释放后可再拿
//  4. 锁名归一：没写命名空间的补 `Global\`

// 判据 1：第一次拿到成功。
func TestAcquireSucceeds(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireIn(dir, "guixu-test-1")
	if err != nil {
		t.Fatalf("第一次拿锁失败: %v", err)
	}
	defer l.Release()

	if l.Name() != `Global\guixu-test-1` {
		t.Errorf("锁名=%q，期望 Global\\guixu-test-1", l.Name())
	}
}

// 判据 2：**同一进程再拿一次 ⇒ 失败，且说清是本进程占着**。
//
// 这一格单开测是因为它是"自占"与"别人占"的分界 ——
// 上层要能区分这两种情况（自己写错了 vs 真有别的实例在跑）。
func TestSecondAcquireInSameProcessFails(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireIn(dir, "guixu-test-2")
	if err != nil {
		t.Fatalf("第一次拿锁失败: %v", err)
	}
	defer l.Release()

	_, err2 := AcquireIn(dir, "guixu-test-2")
	if err2 == nil {
		t.Fatal("第二次拿锁居然成功了")
	}
	if !errors.Is(err2, ErrHeldBySelf) {
		t.Errorf("错误归属不对：%v（应为 ErrHeldBySelf）", err2)
	}
	var held *HeldError
	if !errors.As(err2, &held) {
		t.Fatalf("错误不是 HeldError: %T", err2)
	}
	if !held.BySelf {
		t.Error("BySelf 应为真")
	}
	// 错误信息里要说得清是谁占着
	if held.Holder.PID != os.Getpid() {
		t.Errorf("占者 PID=%d，期望本进程 %d", held.Holder.PID, os.Getpid())
	}
	if !strings.Contains(held.Error(), "本进程") {
		t.Errorf("错误信息没说明是本进程: %q", held.Error())
	}
}

// 判据 3：**释放后可再拿**（锁必须真的放掉了，不许"看起来释放了实际还占着"）。
func TestReleaseAllowsReacquire(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireIn(dir, "guixu-test-3")
	if err != nil {
		t.Fatalf("第一次拿锁失败: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	l2, err := AcquireIn(dir, "guixu-test-3")
	if err != nil {
		t.Fatalf("释放后再拿失败: %v", err)
	}
	defer l2.Release()
}

// 判据 4：Release **可重复调用**（第二次起返回 nil，不许 panic）。
func TestReleaseIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireIn(dir, "guixu-test-4")
	if err != nil {
		t.Fatalf("拿锁失败: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("第一次释放失败: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Errorf("第二次释放应返回 nil，实际: %v", err)
	}
}

// 判据 5：**锁名归一** —— 没写命名空间的补 `Global\`；
// 写了的不许改（单实例要跨登录会话生效）。
func TestQualify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"guixu-single", `Global\guixu-single`},
		{`Global\guixu-single`, `Global\guixu-single`},
		{`Local\guixu-single`, `Local\guixu-single`},
	}
	for _, c := range cases {
		if got := qualify(c.in); got != c.want {
			t.Errorf("qualify(%q)=%q，期望 %q", c.in, got, c.want)
		}
	}
}

// 判据 6：**归墟的锁名是定死的** —— 不许与 旧实现/旧实现同族。
// 出处：docs/地基决策.md §3 命名三件套。
func TestLockNameIsTheAgreedOne(t *testing.T) {
	if Name != "guixu-single" {
		t.Errorf("锁名=%q，期望 guixu-single（docs/地基决策.md §3 定死）", Name)
	}
	// 不许出现旧实现的锁名同族
	for _, forbidden := range []string{"BCU-singleinstance", "旧实现", "旧实现"} {
		if strings.Contains(strings.ToLower(Name), strings.ToLower(forbidden)) {
			t.Errorf("锁名 %q 与旧产品同族（%s）", Name, forbidden)
		}
	}
}

// 判据 7：占者记录要落盘，且**释放后被清掉**（不许留陈旧记录骗下一个实例）。
func TestOwnerRecordWrittenAndCleaned(t *testing.T) {
	dir := t.TempDir()
	l, err := AcquireIn(dir, "guixu-test-7")
	if err != nil {
		t.Fatalf("拿锁失败: %v", err)
	}
	owner := filepath.Join(dir, "guixu-test-7.owner")
	if _, err := os.Stat(owner); err != nil {
		t.Fatalf("占者记录没落盘: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	if _, err := os.Stat(owner); !os.IsNotExist(err) {
		t.Errorf("释放后占者记录还在（会让下一个实例误判有实例在跑）: %v", err)
	}
}

// 判据 8：锁名非法（空）要**明确报错**，不许默默拿一个无名锁。
func TestEmptyNameIsRejected(t *testing.T) {
	if _, err := AcquireIn(t.TempDir(), "  "); err == nil {
		t.Fatal("空锁名应报错")
	}
	if _, err := AcquireIn("", "guixu-test-8"); err == nil {
		t.Fatal("空目录应报错")
	}
}
