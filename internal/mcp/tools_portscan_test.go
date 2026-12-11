package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	winport "guixu/internal/platform/windows"
)

// fakeScan 是 portScanFunc 的假拨号汇总：不发真包，回调口径照真 Scan——
// 每口一次 onPort，Summary 只汇总 open 集。
func fakeScan(open map[int]string) portScanFunc {
	return func(_ context.Context, target string, ports []int, o winport.ScanOptions, onPort func(winport.PortResult)) (winport.Summary, error) {
		var sum winport.Summary
		sum.Target = target
		sum.Total = len(ports)
		for _, p := range ports {
			res := winport.PortResult{Port: p, Latency: time.Millisecond}
			if svc, hit := open[p]; hit {
				res.Status = winport.PortOpen
				res.Service = svc
				sum.Open = append(sum.Open, res)
			} else {
				res.Status = winport.PortClosed
			}
			sum.Scanned++
			if onPort != nil {
				onPort(res)
			}
		}
		return sum, nil
	}
}

func callPortscan(t *testing.T, scan portScanFunc, args map[string]any) (resultPayload, error) {
	t.Helper()
	res, err := portscanHandler(scan)(t.Context(), mcpCallReq(args))
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text, terr := resultText(res)
	if terr != nil {
		return nil, terr
	}
	var payload resultPayload
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("结果不是合法 JSON：%v", err)
	}
	return payload, nil
}

func TestPortscanHandler(t *testing.T) {
	tests := []struct {
		name   string
		args   map[string]any
		wantOK bool
		errAt  string
		check  func(t *testing.T, p resultPayload)
	}{
		{
			name:   "散点+区间解析",
			args:   map[string]any{"target": "10.0.0.1", "ports": "22,80,8000-8002"},
			wantOK: true,
			check: func(t *testing.T, p resultPayload) {
				if p["requested"].(float64) != 5 || p["scanned"].(float64) != 5 {
					t.Errorf("五口应全探：%v", p)
				}
				results := p["results"].([]any)
				if len(results) != 5 {
					t.Fatalf("逐口结果不齐：%d", len(results))
				}
				// 结果按端口升序，open 带服务名。
				first := results[0].(map[string]any)
				if first["port"].(float64) != 22 || first["status"] != "open" || first["service"] != "ssh" {
					t.Errorf("22 应开且有名：%v", first)
				}
				second := results[1].(map[string]any)
				if second["port"].(float64) != 80 || second["status"] != "closed" {
					t.Errorf("80 应 closed：%v", second)
				}
			},
		},
		{
			name:  "超限端口集拒扫不裁剪",
			args:  map[string]any{"target": "10.0.0.1", "ports": "1-201"},
			errAt: "超过单次上限 200",
		},
		{
			name:   "超时钳到 3 秒并标注",
			args:   map[string]any{"target": "10.0.0.1", "ports": "22", "timeoutSeconds": 30},
			wantOK: true,
			check: func(t *testing.T, p resultPayload) {
				if p["timeoutMs"].(float64) != 3000 {
					t.Errorf("超时应钳到 3000ms：%v", p["timeoutMs"])
				}
				if !strings.Contains(p["note"].(string), "钳到上限 3 秒") {
					t.Errorf("钳位要如实标注：%v", p["note"])
				}
			},
		},
		{
			name:  "缺 target 拒",
			args:  map[string]any{"ports": "22"},
			errAt: "缺少 target",
		},
		{
			name:  "坏端口表达式拒",
			args:  map[string]any{"target": "10.0.0.1", "ports": "abc"},
			errAt: "端口表达式非法",
		},
	}
	open := map[int]string{22: "ssh"}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := callPortscan(t, fakeScan(open), tc.args)
			if !tc.wantOK {
				if err == nil || !strings.Contains(err.Error(), tc.errAt) {
					t.Fatalf("错误应含 %q，got %v", tc.errAt, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该出错：%v", err)
			}
			if payload["openCount"].(float64) != 1 {
				t.Errorf("open 计数不对：%v", payload)
			}
			tc.check(t, payload)
		})
	}
}

// 部分探完（ctx 到点收手）必须标 truncated——单独验，因为假件要演"少探"。
func TestPortscanPartialProbeIsHonest(t *testing.T) {
	scan := func(_ context.Context, target string, ports []int, _ winport.ScanOptions, _ func(winport.PortResult)) (winport.Summary, error) {
		return winport.Summary{Target: target, Total: len(ports), Scanned: len(ports) - 1}, nil
	}
	payload, err := callPortscan(t, scan, map[string]any{"target": "10.0.0.1", "ports": "22,80"})
	if err != nil {
		t.Fatalf("不该出错：%v", err)
	}
	if !payload["truncated"].(bool) {
		t.Errorf("没探完必须标 truncated：%v", payload)
	}
	if !strings.Contains(payload["note"].(string), "已探部分是真账") {
		t.Errorf("截断说明要如实：%v", payload["note"])
	}
}

func TestPortscanToolDeclaration(t *testing.T) {
	tool := portscanTool()
	if tool.Name != toolPortscan {
		t.Errorf("工具名不对：%s", tool.Name)
	}
	if !strings.Contains(tool.Description, "出网") {
		t.Error("描述必须如实写主动出网")
	}
	if tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
		t.Error("出网工具必须申报 openWorldHint")
	}
}
