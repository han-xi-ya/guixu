package engine

import (
	"fmt"
	"path/filepath"
	"strings"

	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

type HostedInstance struct {
	Process         procinfo.Process
	Version, Origin string
	Current         bool
}

type ProcessPresence struct {
	Active       string
	StartBlocked string
	Instances    []HostedInstance
}

func (p LocalProcess) Presence(id string) (ProcessPresence, error) {
	pp, err := p.BeginPresence()
	if err != nil {
		return ProcessPresence{}, err
	}
	return pp.Presence(id)
}

// processScanner 是一轮探活需要的进程表问法（procinfo.Scan 是它唯一的实现）。
// 留成接口只为测试能数清"一轮抓了几份快照"—— 同 uptime.go 的 runningSnapshot 口径。
type processScanner interface {
	ByName(name string) ([]*procinfo.Process, error)
}

var openProcessScan = func() (processScanner, error) { return procinfo.Open() }

// PresencePass 是**一轮探活**：一份进程快照 + 一份账本，逐家问。
//
// 为什么要它：Presence(id) 每次都要抓一遍全机进程表、读一遍账本。
// 后台每 5 秒把 50+ 家全问一遍 ⇒ 每轮 50 份快照 + 50 次 JSON 解析，
// 实测占掉界面进程九成的分配量（GC 因此一刻不停，空闲工作集被抬着走）。
// 一轮共用同一份快照还顺带修了口径：这一轮各家的"跑没跑"**说的是同一个时刻**，
// 不会出现第 3 家比第 40 家早两秒、中间进程起落导致的自相矛盾。
//
// 缓存只活在这一轮之内（调用方一轮就弃）：探活要的是"此刻"，
// 跨轮复用旧快照等于编事实（红线 A2）。启停/删除路径**不许**用这一轮的结果
// 复核自己 —— 那类复核仍走 Presence/procinfo 现抓。
type PresencePass struct {
	p     LocalProcess
	scan  processScanner
	book  *ledger.OwnLedger
	dirs  map[string]string
	fails map[string]error
}

// BeginPresence 抓这一轮要用的进程快照与账本。
func (p LocalProcess) BeginPresence() (*PresencePass, error) {
	scan, err := openProcessScan()
	if err != nil {
		return nil, err
	}
	book, err := ledger.ReadOwnLedger(p.root())
	if err != nil {
		return nil, err
	}
	return &PresencePass{
		p: p, scan: scan, book: book,
		dirs: make(map[string]string), fails: make(map[string]error),
	}, nil
}

func (pp *PresencePass) Presence(id string) (ProcessPresence, error) {
	s, err := specOf(id)
	if err != nil {
		return ProcessPresence{}, err
	}
	state, err := pp.presence(s)
	if err == nil {
		switch {
		case len(state.Instances) > 0:
			state.StartBlocked = "已有运行实例，为避免重复启动，请先退出该实例"
		case state.Active == "":
			state.StartBlocked = "没有生效版本，请在版本管理中安装并设为生效"
		default:
			if _, err := pp.dirOf(id, state.Active); err != nil {
				state.StartBlocked = err.Error()
			}
		}
	}
	return state, err
}

func (pp *PresencePass) presence(s spec.Spec) (ProcessPresence, error) {
	state := ProcessPresence{Active: activeOf(pp.book, s.ID)}
	ps, err := pp.scan.ByName(s.Process.Exe)
	if err != nil {
		return state, err
	}
	return pp.classifyInstances(s, state, ps), nil
}

// dirOf 把（家，版本）落到自己落位目录，并把结果（含失败）留在这一轮里。
func (pp *PresencePass) dirOf(id, version string) (string, error) {
	k := id + "\x00" + version
	if d, ok := pp.dirs[k]; ok {
		return d, nil
	}
	if err, ok := pp.fails[k]; ok {
		return "", err
	}
	dir, err := LocalVersionDir(pp.p.root(), pp.book, id, version)
	if err != nil {
		pp.fails[k] = err
		return "", err
	}
	pp.dirs[k] = dir
	return dir, nil
}

func (pp *PresencePass) classifyInstances(s spec.Spec, state ProcessPresence, ps []*procinfo.Process) ProcessPresence {
	return classifyInstances(s, pp.book, state, ps, pp.dirOf)
}

// activeOf 读出这一家认定的生效版本（没认定就是空串，不是错）。
func activeOf(b *ledger.OwnLedger, id string) string {
	if e := b.Entries[id]; e != nil {
		return e.ActiveVersion
	}
	return ""
}

func (p LocalProcess) presence(s spec.Spec, b *ledger.OwnLedger) (ProcessPresence, error) {
	sc, err := procinfo.Open()
	if err != nil {
		return activeState(s, b), err
	}
	state := activeState(s, b)
	ps, err := sc.ByName(s.Process.Exe)
	if err != nil {
		return state, err
	}
	return p.classifyInstances(s, b, state, ps), nil
}

func activeState(s spec.Spec, b *ledger.OwnLedger) ProcessPresence {
	return ProcessPresence{Active: activeOf(b, s.ID)}
}

func (p LocalProcess) classifyInstances(s spec.Spec, b *ledger.OwnLedger, state ProcessPresence, ps []*procinfo.Process) ProcessPresence {
	return classifyInstances(s, b, state, ps, func(id, version string) (string, error) {
		return LocalVersionDir(p.root(), b, id, version)
	})
}

// classifyInstances 给在跑的实例定"本地/外部/来源未核实"与版本。
//
// dirOf 是"这一家这一版落在哪个目录"的问法：一轮探活传缓存版，
// 启停复核传现算版 —— 后者不许拿缓存演"我刚查过"。
func classifyInstances(s spec.Spec, b *ledger.OwnLedger, state ProcessPresence, ps []*procinfo.Process, dirOf func(id, version string) (string, error)) ProcessPresence {
	e := b.Entries[s.ID]
	for _, x := range ps {
		i := HostedInstance{Process: *x, Origin: "外部", Version: "未知"}
		if x.DetailErr != nil || x.Path == "" {
			i.Origin = "来源未核实"
		} else {
			dir := filepath.Base(filepath.Dir(x.Path))
			candidate := strings.TrimPrefix(dir, s.ID+"_")
			if _, err := ParseVersion(candidate); err == nil {
				i.Version = candidate + "（目录标识）"
			}
			if e != nil {
				for _, v := range e.Versions {
					dir, err := dirOf(s.ID, v)
					if err != nil {
						continue
					}
					exe := filepath.Join(dir, s.Process.Exe)
					if strings.EqualFold(filepath.Clean(x.Path), exe) {
						i.Version = v
						i.Origin = "本地"
						i.Current = v == state.Active
						break
					}
				}
			}
		}
		state.Instances = append(state.Instances, i)
	}
	return state
}

// Bind the operation to the displayed active version and, for stopping, the displayed instance.
func (p LocalProcess) ControlCurrent(id, active string, target *HostedInstance, force bool) error {
	return p.control(id, active, target, force, false)
}

func (p LocalProcess) ResetCurrent(id, active string, target HostedInstance) error {
	return p.control(id, active, &target, false, true)
}

func (p LocalProcess) control(id, active string, target *HostedInstance, force, reset bool) error {
	s, err := specOf(id)
	if err != nil {
		return err
	}
	if s.Process.SessionOwned {
		return fmt.Errorf("%s 只能由持有该子进程的会话控制", s.NameCN)
	}
	return ledger.WithOwnWrite(p.root(), func(b *ledger.OwnLedger) error {
		e := b.Entries[id]
		if e == nil || e.ActiveVersion != active {
			return fmt.Errorf("生效版本已变化，请刷新")
		}
		dir, err := LocalVersionDir(p.root(), b, id, active)
		if err != nil {
			return err
		}
		st, err := p.presence(s, b)
		if err != nil {
			return err
		}
		if target == nil {
			if len(st.Instances) > 0 {
				return fmt.Errorf("已有实例在场，未启动第二份")
			}
			if s.Quirks.SharedProfile != "" {
				if err := prepareSharedProfile(p.root(), b, s, dir); err != nil {
					return err
				}
			}
			return p.launchVersion(s, filepath.Join(dir, s.Process.Exe))
		}
		for _, i := range st.Instances {
			if i.Current && i.Process.PID == target.Process.PID && i.Process.StartedAt.Equal(target.Process.StartedAt) && strings.EqualFold(i.Process.Path, target.Process.Path) {
				if reset {
					return procexec.PostResetVerified(i.Process, s.Process.WindowClass, s.Process.ResetHotkey)
				}
				return procexec.StopVerified(i.Process, s.Process.WindowClass, s.Process.QuitPipe, s.Process.QuitPipeLine, force, p.wait())
			}
		}
		return fmt.Errorf("未找到身份相符的生效版本实例，未执行请求")
	})
}
