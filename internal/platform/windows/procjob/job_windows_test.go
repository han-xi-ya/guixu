package procjob

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// 真行为：把活进程挂进 job，关掉 job 句柄（模拟宿主死亡）→ 内核必须
// 杀进程。5 秒内 Wait 不回即失败。用 ping 当被管进程，无网络依赖（打本机）。
func TestJobKillOnClose(t *testing.T) {
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	job, err := Start()
	if err != nil {
		t.Fatalf("Start：%v", err)
	}
	if err := job.Assign(uint32(cmd.Process.Pid)); err != nil {
		t.Fatalf("Assign：%v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close：%v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("job 句柄已关，进程还活着——KILL_ON_JOB_CLOSE 没生效")
	}
}
