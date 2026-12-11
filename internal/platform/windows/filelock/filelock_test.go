//go:build windows

package filelock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 判据用**真实形状**的夹具：真去抢锁、真去起子进程。
// 假数据会把"独占打开挡人""区间锁与共享模式两道都要"这些真实坑全测不出来。

func TestAcquireFirstWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guixu-single.lock")

	lock, err := Acquire(path)
	if err != nil {
		t.Fatalf("第一次加锁应当成功：%v", err)
	}
	defer lock.Release()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("锁文件应当被创建出来：%v", err)
	}
	if lock.Path() != path {
		t.Fatalf("锁文件路径应当是 %s，实际 %s", path, lock.Path())
	}
}

func TestAcquireSecondBlockedMutuallyExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guixu-single.lock")

	first, err := Acquire(path)
	if err != nil {
		t.Fatalf("第一次加锁应当成功：%v", err)
	}
	defer first.Release()

	second, err := Acquire(path)
	if err == nil {
		second.Release()
		t.Fatal("第二次加锁应当失败（互斥被破坏）")
	}
	if !errors.Is(err, ErrHeld) {
		t.Fatalf("失败原因应当是 ErrHeld，实际：%v", err)
	}
	// 上层只许看见 ErrHeld 这个意图，不许看见 Win32 错误码
	if strings.Contains(err.Error(), "ERROR_") || strings.Contains(err.Error(), "syscall.Errno") {
		t.Fatalf("错误信息不该把 Win32 错误码漏给上层：%v", err)
	}
}

func TestReleaseAllowsReacquire(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guixu-single.lock")

	first, err := Acquire(path)
	if err != nil {
		t.Fatalf("第一次加锁应当成功：%v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("放锁应当成功：%v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("重复放锁应当无害：%v", err)
	}

	second, err := Acquire(path)
	if err != nil {
		t.Fatalf("放掉之后应当能再抢：%v", err)
	}
	second.Release()
}

func TestAcquireCreatesMissingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runtime", "deep")
	path := filepath.Join(dir, "guixu-single.lock")

	lock, err := Acquire(path)
	if err != nil {
		t.Fatalf("应当自己建目录并加锁：%v", err)
	}
	lock.Release()
}

func TestAcquireEmptyPathIsError(t *testing.T) {
	if _, err := Acquire(""); err == nil {
		t.Fatal("空路径应当报错")
	}
}

// TestAcquire_另一个进程占着时抢不到 —— 跨进程互斥的真证据。
//
// 起一个子进程（重跑本测试二进制）去占锁，父进程去抢 ⇒ 必须抢不到，
// 且错因是 ErrHeld。同一进程内的互斥只能证明"同进程"，证不了"跨进程"。
func TestAcquireBlockedByAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guixu-single.lock")

	child := startHolder(t, dir, path)
	defer child.stop()

	if _, err := Acquire(path); err == nil {
		t.Fatal("子进程占着的时候，父进程应当抢不到")
	} else if !errors.Is(err, ErrHeld) {
		t.Fatalf("失败原因应当是 ErrHeld，实际：%v", err)
	}

	// 子进程被杀掉 ⇒ 锁由操作系统释放 ⇒ 父进程这时能抢到
	child.stop()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lock, err := Acquire(path)
		if err == nil {
			lock.Release()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("子进程退出后应当能抢到锁：%v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// holderProc 是"占着锁的子进程"。
type holderProc struct {
	cmd *exec.Cmd
	pid int
}

// startHolder 起一个子进程去占锁，等到它说 READY 才返回。
func startHolder(t *testing.T, dir, path string) *holderProc {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHolderProcess$")
	cmd.Env = append(os.Environ(),
		"GUIXU_TEST_HELPER=1",
		"GUIXU_TEST_DIR="+dir,
		"GUIXU_TEST_PATH="+path,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("取子进程 stdout 失败：%v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("起子进程失败：%v", err)
	}
	p := &holderProc{cmd: cmd}

	ready := make(chan int, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "READY ") {
				if pid, err := strconv.Atoi(strings.TrimPrefix(line, "READY ")); err == nil {
					ready <- pid
					return
				}
			}
			if strings.HasPrefix(line, "HELPER-ERROR ") {
				ready <- 0
				return
			}
		}
		ready <- 0
	}()

	select {
	case pid := <-ready:
		if pid == 0 {
			cmd.Process.Kill()
			t.Fatal("子进程没能拿到锁")
		}
		p.pid = pid
		return p
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("子进程迟迟没拿到锁")
		return nil
	}
}

// stop 杀掉子进程（可重复调用）。
func (p *holderProc) stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	p.cmd.Process.Kill()
	p.cmd.Wait()
	p.cmd = nil
}

// TestHelperHolderProcess 只在子进程里跑：占住锁，然后挂住等人来抢。
func TestHelperHolderProcess(t *testing.T) {
	if os.Getenv("GUIXU_TEST_HELPER") != "1" {
		t.Skip("只在子进程里跑")
	}
	path := os.Getenv("GUIXU_TEST_PATH")
	lock, err := Acquire(path)
	if err != nil {
		fmt.Fprintf(os.Stdout, "HELPER-ERROR %v\n", err)
		os.Exit(3)
	}
	fmt.Fprintf(os.Stdout, "READY %d\n", os.Getpid())
	// 挂住，直到父进程把我杀掉
	time.Sleep(60 * time.Second)
	lock.Release()
}
