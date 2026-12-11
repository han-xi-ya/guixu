//go:build windows

package procinfo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 判据拿**真进程**做夹具：拿本测试进程自己当被查对象。
// 假 PID 测不出"路径读不到""启动时间为零"这些真坑。

func TestQuerySelfHasPathAndStartTime(t *testing.T) {
	pid := uint32(os.Getpid())
	p, err := Query(pid)
	if err != nil {
		t.Fatalf("查自己的进程应当成功：%v", err)
	}
	if p.PID != pid {
		t.Fatalf("PID 应当是 %d，实际 %d", pid, p.PID)
	}
	if !strings.HasSuffix(strings.ToLower(p.Name), ".exe") {
		t.Fatalf("进程名应当是 exe 文件名，实际 %q", p.Name)
	}
	if p.Path == "" {
		t.Fatal("自己的进程路径应当读得到")
	}
	if !strings.EqualFold(filepath.Base(p.Path), p.Name) {
		t.Fatalf("路径基名 %q 与进程名 %q 对不上", filepath.Base(p.Path), p.Name)
	}
	if p.StartedAt.IsZero() {
		t.Fatal("启动时间不应当是零值")
	}
	if p.StartedAt.After(time.Now()) {
		t.Fatalf("启动时间不该在未来：%v", p.StartedAt)
	}
	if p.DetailErr != nil {
		t.Fatalf("详情不该有错：%v", p.DetailErr)
	}
}

func TestQueryMissingPIDIsExplicitError(t *testing.T) {
	pid := unusedPID(t)
	p, err := Query(pid)
	if err == nil {
		t.Fatalf("查不存在的 PID %d 应当报错，实际返回了 %+v", pid, p)
	}
	if p != nil {
		t.Fatalf("查不存在的 PID 不该返回半截数据：%+v", p)
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应当是 ErrNotFound，实际：%v", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprint(pid)) {
		t.Fatalf("错误信息应当带上 PID %d：%v", pid, err)
	}
}

func TestQueryPIDZeroIsRejected(t *testing.T) {
	if _, err := Query(0); err == nil {
		t.Fatal("PID 0 应当报错")
	} else if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应当是 ErrNotFound，实际：%v", err)
	}
}

func TestIsAlive(t *testing.T) {
	if !IsAlive(uint32(os.Getpid())) {
		t.Fatal("自己当然是活的")
	}
	if IsAlive(unusedPID(t)) {
		t.Fatal("不存在的 PID 应当判死")
	}
	if IsAlive(0) {
		t.Fatal("PID 0 不该判活")
	}
}

func TestFindByNameFindsSelf(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取自己路径失败：%v", err)
	}
	base := filepath.Base(exe)

	got, err := FindByName(base)
	if err != nil {
		t.Fatalf("按名查应当成功：%v", err)
	}
	if !containsPID(got, uint32(os.Getpid())) {
		t.Fatalf("按名 %q 查应当查到自己，实际：%+v", base, got)
	}

	// 不带 .exe 也应当认得
	got2, err := FindByName(strings.TrimSuffix(base, filepath.Ext(base)))
	if err != nil {
		t.Fatalf("按名查应当成功：%v", err)
	}
	if !containsPID(got2, uint32(os.Getpid())) {
		t.Fatalf("不带扩展名 %q 也该查到自己，实际：%+v", base, got2)
	}
}

func TestFindByNameMissingReturnsEmptyNotError(t *testing.T) {
	got, err := FindByName("guixu-no-such-process-xyz")
	if err != nil {
		t.Fatalf("查不到不算报错（是事实，不是故障）：%v", err)
	}
	if len(got) != 0 {
		t.Fatalf("应当是空列表，实际：%+v", got)
	}
}

func TestFindByPathFindsSelf(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取自己路径失败：%v", err)
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		t.Fatalf("取绝对路径失败：%v", err)
	}
	got, err := FindByPath(abs)
	if err != nil {
		t.Fatalf("按路径查应当成功：%v", err)
	}
	if !containsPID(got, uint32(os.Getpid())) {
		t.Fatalf("按路径 %q 查应当查到自己，实际：%+v", abs, got)
	}
}

func TestScanServesSeveralNamesFromOneSnapshot(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("取自己路径失败：%v", err)
	}
	sc, err := Open()
	if err != nil {
		t.Fatalf("抓进程表失败：%v", err)
	}
	// 同一份快照连问三个名字：自己、另一个真在跑的系统进程、以及不存在的名字。
	// 这一条盯的就是"一轮问多家不该重抓快照"：查完第一家，快照仍要答得出后面几家。
	self, err := sc.ByName(filepath.Base(exe))
	if err != nil {
		t.Fatalf("按名查自己失败：%v", err)
	}
	if !containsPID(self, uint32(os.Getpid())) {
		t.Fatalf("第一轮查不到自己：%+v", self)
	}
	csrss, err := sc.ByName("csrss.exe")
	if err != nil {
		t.Fatalf("按名查 csrss 失败：%v", err)
	}
	if len(csrss) == 0 {
		t.Fatal("csrss.exe 应当在跑（会话管理器），一轮里第二家就查空了")
	}
	missing, err := sc.ByName("guixu-no-such-process-xyz")
	if err != nil || len(missing) != 0 {
		t.Fatalf("不存在的名字应当是空列表且不算错，实际：%+v %v", missing, err)
	}
	if byPath, err := sc.ByPath(exe); err != nil || !containsPID(byPath, uint32(os.Getpid())) {
		t.Fatalf("同一份快照按路径查应当查到自己：%+v %v", byPath, err)
	}
	// 复用同一份快照再查一次自己，结果必须一致（不许被上一轮掏空）。
	again, err := sc.ByName(filepath.Base(exe))
	if err != nil || len(again) != len(self) {
		t.Fatalf("重复查同一名结果漂移：%+v vs %+v (%v)", again, self, err)
	}
}

func TestFindByEmptyIsError(t *testing.T) {
	if _, err := FindByName(""); err == nil {
		t.Fatal("空进程名应当报错")
	}
	if _, err := FindByPath(""); err == nil {
		t.Fatal("空路径应当报错")
	}
}

// unusedPID 找一个当前确定没人用的 PID。
func unusedPID(t *testing.T) uint32 {
	t.Helper()
	entries, err := snapshot()
	if err != nil {
		t.Fatalf("抓进程快照失败：%v", err)
	}
	used := map[uint32]bool{}
	for i := range entries {
		used[entries[i].ProcessID] = true
	}
	for pid := uint32(0x7FFF0000); pid < 0x7FFF0100; pid++ {
		if !used[pid] {
			return pid
		}
	}
	t.Fatal("找不到没被占用的 PID")
	return 0
}

func containsPID(list []*Process, pid uint32) bool {
	for _, p := range list {
		if p.PID == pid {
			return true
		}
	}
	return false
}
