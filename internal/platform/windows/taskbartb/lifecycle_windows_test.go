//go:build windows

package taskbartb

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"guixu/internal/platform/windows/procexec"
)

// 生命周期全部走注入桩：**测试绝不真起 TaskbarTB**（它会改机主任务栏，红线），
// 文件动作也只落在 t.TempDir() 里。

type fakeOps struct {
	pids     []uint32 // findFn 的"此刻进程表"
	started  []string // 真起过的 exe 路径
	stopped  []uint32 // 真停过的 PID
	startErr error
	findErr  error
	stopErr  error
	// stopKeeps true = stopFn 报"成功"但进程表纹丝不动（模拟没停干净）。
	stopKeeps bool
}

func (f *fakeOps) manager(root string) *Manager {
	m := New(root)
	m.startFn = func(exePath string) (uint32, error) {
		if f.startErr != nil {
			return 0, f.startErr
		}
		f.started = append(f.started, exePath)
		f.pids = append(f.pids, 4242)
		return 4242, nil
	}
	m.stopFn = func(pid uint32) (procexec.Result, error) {
		f.stopped = append(f.stopped, pid)
		if !f.stopKeeps {
			f.pids = slices.DeleteFunc(f.pids, func(p uint32) bool { return p == pid })
		}
		if f.stopErr != nil {
			return 0, f.stopErr
		}
		return procexec.ClosedGracefully, nil
	}
	m.findFn = func(string) ([]uint32, error) {
		if f.findErr != nil {
			return nil, f.findErr
		}
		return slices.Clone(f.pids), nil
	}
	return m
}

func TestStartLifecycle(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{}
	m := f.manager(root)

	if st := m.Status(); st.Running || st.PID != 0 || st.Note != "" {
		t.Fatalf("初始应为未运行： %+v", st)
	}
	st, err := m.Start()
	if err != nil {
		t.Fatalf("启动失败：%v", err)
	}
	if !st.Running || st.PID != 4242 || st.Note != "已启动" {
		t.Fatalf("启动结果不如实： %+v", st)
	}
	want := ExePath(root)
	if len(f.started) != 1 || f.started[0] != want {
		t.Fatalf("起的不是释放出的那份： %v", f.started)
	}
	// 再点一次 Start：不许重复起进程，如实报"已在运行"。
	st, err = m.Start()
	if err != nil || !st.Running || st.Note != "已在运行，未重复启动" {
		t.Fatalf("已在跑还重复启动：%+v err=%v", st, err)
	}
	if len(f.started) != 1 {
		t.Fatalf("startFn 被调了 %d 次，应只有 1 次", len(f.started))
	}
	// 释放产物真的落了盘（Start 内含 Extract）。
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("exe 没释放出来：%v", err)
	}
}

func TestStartFailureIsHonest(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{startErr: errors.New("桩：起不来")}
	st, err := f.manager(root).Start()
	if err == nil || st.Running || !strings.Contains(st.Note, "启动失败") {
		t.Fatalf("启动失败被粉饰了： %+v err=%v", st, err)
	}
}

func TestStartWithBrokenEnumerationDoesNotSpawn(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{findErr: errors.New("桩：进程表读不了")}
	st, err := f.manager(root).Start()
	if err == nil || len(f.started) != 0 {
		t.Fatalf("枚举坏了还硬起进程： %+v err=%v", st, err)
	}
	if !strings.Contains(st.Note, "无法枚举") {
		t.Fatalf("不如实说查不了： %+v", st)
	}
}

func TestStopLifecycle(t *testing.T) {
	root := t.TempDir()
	f := &fakeOps{pids: []uint32{111, 222}} // 多实例也要停干净
	st, err := f.manager(root).Stop()
	if err != nil {
		t.Fatalf("停止失败：%v", err)
	}
	if st.Running {
		t.Fatalf("复核仍在跑却报成功： %+v", st)
	}
	if !slices.Equal(f.stopped, []uint32{111, 222}) {
		t.Fatalf("实例漏停： %v", f.stopped)
	}
	if !strings.Contains(st.Note, "PID 111") || !strings.Contains(st.Note, "PID 222") {
		t.Fatalf("逐实例结果没入账：%+v", st)
	}
}

func TestStopWhenNotRunningSaysSo(t *testing.T) {
	f := &fakeOps{}
	st, err := f.manager(t.TempDir()).Stop()
	if err != nil || st.Running || len(f.stopped) != 0 {
		t.Fatalf("没在跑却装作了事：%+v err=%v stopped=%v", st, err, f.stopped)
	}
	if st.Note != "本来就未在运行，未做任何操作" {
		t.Fatalf("不如实报空转：%+v", st)
	}
}

func TestStopStillAliveIsError(t *testing.T) {
	f := &fakeOps{pids: []uint32{4242}, stopKeeps: true}
	st, err := f.manager(t.TempDir()).Stop()
	if err == nil || !st.Running {
		t.Fatalf("没停干净却被当成成功： %+v err=%v", st, err)
	}
	if !strings.Contains(err.Error(), "未结束") {
		t.Fatalf("错误文案不指名： %v", err)
	}
}

func TestStopErrorOnLastAliveIsStillReported(t *testing.T) {
	// 进程确实没了（复核不跑），但停止过程报过错 → 错误如实带回，不吞。
	f := &fakeOps{pids: []uint32{7}, stopErr: errors.New("桩：拒绝访问")}
	st, err := f.manager(t.TempDir()).Stop()
	if err == nil {
		t.Fatal("过程报错被吞了")
	}
	if st.Running {
		t.Fatalf("复核说没跑却 Running：%+v", st)
	}
}

func TestStatusFindErrorIsNotSilence(t *testing.T) {
	f := &fakeOps{findErr: errors.New("桩：进程表读不了")}
	st := f.manager(t.TempDir()).Status()
	if st.Running || !strings.Contains(st.Note, "无法枚举") {
		t.Fatalf("枚举失败被当成没在跑还闭嘴：%+v", st)
	}
}

// TestBuildINIProducesRealConfig 是方案 B 落地闸：BuildINI 产出的字节必须能被
// parseINI 读回、编码/换行与软件自写文件同形（UTF-16 LE + BOM、CRLF），
// 非法配置则拒写。
func TestBuildINIProducesRealConfig(t *testing.T) {
	c := DefaultConfig()
	c.Mode = 2
	c.Opacity = 40
	c.Color = "#1A2B3C"
	out, err := BuildINI(c)
	if err != nil {
		t.Fatalf("BuildINI 失败：%v", err)
	}
	if !bytes.HasPrefix(out, []byte{0xFF, 0xFE}) {
		t.Fatal("产物不是 UTF-16 LE + BOM（与实测样本不同形）")
	}
	if !bytes.Contains(out, []byte{0x0D, 0x00, 0x0A, 0x00}) { // UTF-16 下的 CRLF
		t.Fatal("产物不是 CRLF 换行（与实测样本不同形）")
	}
	d, err := parseINI(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.config(); got != c {
		t.Fatalf("序列化再解析变了样： %+v != %+v", got, c)
	}
	if _, err := BuildINI(Config{Mode: 9, Opacity: 120}); err == nil {
		t.Fatal("非法配置没被拒写")
	}
}
