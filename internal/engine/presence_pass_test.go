package engine

import (
	"testing"

	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// countScan 是带计数的进程表：记着被抓了几份、按哪些名字查过。
type countScan struct {
	opens   *int
	queries *[]string
}

func (c countScan) ByName(name string) ([]*procinfo.Process, error) {
	*c.queries = append(*c.queries, name)
	return nil, nil
}

// 一轮探活只许抓一份进程快照：这是"启动就把空闲工作集抬到 70+ MiB"的根因，
// 回归一次就还回每轮 50+ 份全机进程表。
func TestPresencePassScansProcessesOncePerRound(t *testing.T) {
	opens := 0
	var queries []string
	old := openProcessScan
	openProcessScan = func() (processScanner, error) {
		opens++
		return countScan{opens: &opens, queries: &queries}, nil
	}
	defer func() { openProcessScan = old }()

	var ids []string
	for _, s := range spec.All() {
		if s.Process.Exe != "" {
			ids = append(ids, s.ID)
		}
		if len(ids) == 3 {
			break
		}
	}
	if len(ids) < 2 {
		t.Fatal("目录里没找到两家可查进程的软件，测不出重复抓取")
	}

	pass, err := (LocalProcess{OwnRoot: t.TempDir()}).BeginPresence()
	if err != nil {
		t.Fatal(err)
	}
	// 问三家、每家问两遍（模拟一轮里表与页头都要它的运行态）。
	for _, round := range []int{0, 1} {
		for _, id := range ids {
			if _, err := pass.Presence(id); err != nil {
				t.Fatalf("Presence(%s) 第 %d 遍失败：%v", id, round, err)
			}
		}
	}
	if opens != 1 {
		t.Errorf("一轮抓了 %d 份进程快照，应为 1", opens)
	}
	if want := 2 * len(ids); len(queries) != want {
		t.Errorf("查了 %d 次进程名，应为 %d（每次查询仍要走一遍筛选）", len(queries), want)
	}

	// 但下一轮**必须**重抓：拿上一轮的快照说"现在"是编事实（红线 A2）。
	if _, err := (LocalProcess{OwnRoot: t.TempDir()}).BeginPresence(); err != nil {
		t.Fatal(err)
	}
	if opens != 2 {
		t.Errorf("新一轮只抓了 %d 份快照（累计），应为 2 —— 跨轮复用旧快照不许", opens)
	}
}

// Presence(id) 单发仍然现抓（启停复核不许吃到缓存）。
func TestPresenceSingleShotIsFresh(t *testing.T) {
	opens := 0
	var queries []string
	old := openProcessScan
	openProcessScan = func() (processScanner, error) {
		opens++
		return countScan{opens: &opens, queries: &queries}, nil
	}
	defer func() { openProcessScan = old }()

	var id string
	for _, s := range spec.All() {
		if s.Process.Exe != "" {
			id = s.ID
			break
		}
	}
	if id == "" {
		t.Fatal("目录里没有可查进程的软件")
	}
	p := LocalProcess{OwnRoot: t.TempDir()}
	for range 2 {
		if _, err := p.Presence(id); err != nil {
			t.Fatalf("Presence(%s) 单发失败：%v", id, err)
		}
	}
	if opens != 2 {
		t.Errorf("两次单发共用了一次快照（opens=%d），单发必须现抓", opens)
	}
}
