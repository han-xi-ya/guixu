package mcp

import (
	"context"
	"sort"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// hostedApp 是一家已托管软件的实况。字段口径与 CLI `guixu status` 同源：
// "托管"以归墟自己的账本为准，"在跑"分**自己落位里的实例**与**别处的实例**，
// 路径读不到的实例单列 unverified，不折进任何一边（红线 A2：不许编事实）。
type hostedApp struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	ActiveVersion string   `json:"activeVersion,omitempty"`
	Versions      []string `json:"versions"`
	// Placed 表示生效版本在自己落位里真实存在（无生效版本恒为 false）。
	Placed bool `json:"placed"`
	// Running 表示至少有一个"本地"（归墟落位里的）实例在场。
	Running bool     `json:"running"`
	PIDs    []uint32 `json:"pids,omitempty"`
	// External 是别处落位在跑的实例数；Unverified 是路径读不到、无从分家的实例数。
	External   int    `json:"external"`
	Unverified int    `json:"unverified"`
	Note       string `json:"note,omitempty"`
}

// statusProbe 是逐家实况的问法（真装配 = engine.PresencePass 一轮快照；
// 表驱动测试注入假件，不碰真进程表）。
type statusProbe interface {
	Presence(id string) (engine.ProcessPresence, error)
	Placed(id, version string) bool
}

// collectHosted 按账本装配托管清单。entries 里没有版本条目的家不算"已托管"
// （与 CLI status 的"未托管"口径一致）；filter 非空时只查那一家。
// 探活失败折成该家的 note（账本事实照常给出），不让一家拖垮整表。
func collectHosted(led *ledger.OwnLedger, probe statusProbe, filter string) []hostedApp {
	var out []hostedApp
	ids := make([]string, 0, len(led.Entries))
	for id := range led.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if filter != "" && id != filter {
			continue
		}
		e := led.Entries[id]
		if e == nil || len(e.Versions) == 0 {
			continue
		}
		app := hostedApp{ID: id, Versions: e.Versions, ActiveVersion: e.ActiveVersion}
		var notes []string
		if s, ok := spec.Get(id); ok {
			app.Name = s.NameCN
		} else {
			notes = append(notes, "没有登记 spec")
		}
		if app.ActiveVersion == "" {
			notes = append(notes, "没有生效版本")
		} else {
			app.Placed = probe.Placed(id, app.ActiveVersion)
			if !app.Placed {
				notes = append(notes, "生效版本落位缺失")
			}
		}
		st, err := probe.Presence(id)
		if err != nil {
			notes = append(notes, "探活失败")
		}
		app.Note = strings.Join(notes, "；")
		if err != nil {
			out = append(out, app)
			continue
		}
		for _, inst := range st.Instances {
			switch inst.Origin {
			case "本地":
				app.Running = true
				app.PIDs = append(app.PIDs, inst.Process.PID)
			case "外部":
				app.External++
			default:
				app.Unverified++
			}
		}
		out = append(out, app)
	}
	return out
}

// passProbe 把 engine.PresencePass 适配到 statusProbe（一轮快照，各家同一时刻）。
type passProbe struct {
	pp  *engine.PresencePass
	cat engine.OwnCatalog
}

func (p passProbe) Presence(id string) (engine.ProcessPresence, error) { return p.pp.Presence(id) }

func (p passProbe) Placed(id, version string) bool {
	_, err := p.cat.InstalledPath(id, version)
	return err == nil
}

// hostedStatusHandler 组 guixu_hosted_status 的处理器；每次调用现读账与快照，
// 不缓存（"跑没跑"要的是此刻，跨调用复用旧账等于编事实）。
func hostedStatusHandler(root string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		filter := req.GetString("id", "")
		lp := engine.LocalProcess{OwnRoot: root}
		led, err := ledger.ReadOwnLedger(lp.Root())
		if err != nil {
			return mcp.NewToolResultErrorf("读归墟账本失败：%v（可在归墟界面修复后重试）", err), nil
		}
		pp, err := lp.BeginPresence()
		if err != nil {
			return mcp.NewToolResultErrorf("本机进程快照不可用：%v", err), nil
		}
		apps := collectHosted(led, passProbe{pp: pp, cat: engine.OwnCatalog{Root: lp.Root()}}, filter)
		payload := resultPayload{"count": len(apps), "apps": apps}
		if filter != "" && len(apps) == 0 {
			payload["note"] = "账本里没有名为 " + filter + " 的托管条目（未托管或标识有误）"
		}
		return textResult(payload)
	}
}

// hostedStatusTool 声明托管实况工具（只读、不出网，见包规 1/3）。
func hostedStatusTool() mcp.Tool {
	t := mcp.NewTool(toolHostedStatus,
		mcp.WithDescription("只读查询归墟托管软件的实况清单：每家的标识、中文名、生效版本、"+
			"已托管版本、生效版本是否落位、归墟落位里的实例是否在跑（含 pid）、别处实例计数、"+
			"路径不可核实实例计数。只读本机账本与进程表，不修改任何软件状态，不出网。"+
			"可选参数 id 精确查一家。"),
		mcp.WithString("id", mcp.Description("软件标识（账本里的键）；留空返回全部已托管清单")),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
	)
	return t
}
