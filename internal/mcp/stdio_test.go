package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/environment/detect"
	winport "guixu/internal/platform/windows"
	machineinfo "guixu/internal/platform/windows/sysinfo"
)

// jsonrpcFrame 是 stdio 帧的通用壳（newline-delimited JSON-RPC 2.0）。
type jsonrpcFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// TestStdioFrameSmoke 帧级冒烟：内存管道跑 initialize → tools/list →
// 抽几枚工具各调一发，断言工具面（名字与风险次序）、结果信封与错误语义。
func TestStdioFrameSmoke(t *testing.T) {
	fake := &fakeLAN{
		links: []scanLink{{Name: "WLAN", LUID: 9, Local: netip.MustParseAddr("192.168.50.20"),
			Subnet: netip.MustParsePrefix("192.168.50.0/24")}},
		macs:  map[string]string{"192.168.50.1": "02:00:00:00:50:01"},
		names: map[string]string{"192.168.50.1": "router.home"},
	}
	root := t.TempDir() // 显式关停 portkill（默认全开世界里要测闸就得先关它）
	writeAccessFile(t, root, allowedDoc(false))
	rel := &fakeRelease{}
	srv := NewMCPServer(Deps{
		OwnRoot: root, Version: "smoke", Neighbors: fake,
		Env: &fakeEnv{all: []detect.ToolInfo{{Name: "git", Status: detect.StatusInstalled, Version: "2.47.0"}}},
		Machine: func() machineinfo.Report {
			return machineinfo.Report{Machine: machineinfo.MachineInfo{Hostname: "SMOKE"}}
		},
		PortProbe: func(context.Context, string, []int, winport.ScanOptions, func(winport.PortResult)) (winport.Summary, error) {
			return winport.Summary{Target: "ghost", Scanned: 0}, nil
		},
		Release: rel,
		Tokens:  newKillTokens(portkillTokenTTL, nil),
	})

	reqR, reqW := io.Pipe() // 客户端 → server
	respR, respW := io.Pipe()

	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	listenDone := make(chan error, 1)
	go func() { listenDone <- server.NewStdioServer(srv).Listen(sctx, reqR, respW) }()
	_ = listenDone

	sc := bufio.NewScanner(respR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	send := func(f jsonrpcFrame) {
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatalf("帧序列化失败：%v", err)
		}
		if _, err := reqW.Write(append(b, '\n')); err != nil {
			t.Fatalf("发送失败：%v", err)
		}
	}
	expect := func(id any) jsonrpcFrame {
		t.Helper()
		deadline := time.AfterFunc(15*time.Second, func() {
			respW.CloseWithError(context.DeadlineExceeded) // 解除读阻塞
		})
		defer deadline.Stop()
		for sc.Scan() {
			var fr jsonrpcFrame
			if err := json.Unmarshal(sc.Bytes(), &fr); err != nil {
				t.Fatalf("收到非 JSON 帧：%q", sc.Text())
			}
			if fr.ID != nil && jsonID(fr.ID) == jsonID(id) {
				if fr.Error != nil {
					t.Fatalf("id=%v 报协议错误 %d：%s", id, fr.Error.Code, fr.Error.Message)
				}
				return fr
			}
		}
		t.Fatalf("管道提前结束：%v", sc.Err())
		return jsonrpcFrame{}
	}

	// 1) initialize。
	send(jsonrpcFrame{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "smoke", "version": "0"},
	}})
	var initRes struct {
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	mustResult(t, expect(1), &initRes)
	if initRes.ServerInfo.Name != "guixu" || initRes.ServerInfo.Version != "smoke" {
		t.Errorf("serverInfo 不对：%+v", initRes.ServerInfo)
	}
	send(jsonrpcFrame{JSONRPC: "2.0", Method: "notifications/initialized"})

	// 2) tools/list：七工具面八枚名字（portkill 二段式一对）。线上次序由
	// mcp-go 按名字典排布（server.handleListTools 自带排序）；风险次序是
	// NewMCPServer 的注册序，帧级测试钉住"名字集合恰好如此、不多不少"。
	send(jsonrpcFrame{JSONRPC: "2.0", ID: 2, Method: "tools/list"})
	var listRes struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"tools"`
	}
	mustResult(t, expect(2), &listRes)
	wantTools := []string{
		toolEnvcheck, toolHostedStatus, toolLanScan, toolLogRead,
		toolPortkillExecute, toolPortkillPrepare, toolPortscan, toolSysinfo, // 字典序 = 线上序
	}
	if len(listRes.Tools) != len(wantTools) {
		t.Fatalf("工具面数量不对：%+v", listRes.Tools)
	}
	for i, name := range wantTools {
		if listRes.Tools[i].Name != name {
			t.Fatalf("第 %d 枚应是 %s，got %+v", i, name, listRes.Tools)
		}
	}

	// 3) guixu_hosted_status：空数据根 = 空账本，出空清单而非错误。
	send(jsonrpcFrame{JSONRPC: "2.0", ID: 3, Method: "tools/call", Params: map[string]any{
		"name":      toolHostedStatus,
		"arguments": map[string]any{},
	}})
	var callRes struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	mustResult(t, expect(3), &callRes)
	if callRes.IsError || len(callRes.Content) == 0 {
		t.Fatalf("托管查询不该出错：%+v", callRes)
	}
	var payload struct {
		Count int `json:"count"`
		Apps  []struct {
			ID string `json:"id"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte(callRes.Content[0].Text), &payload); err != nil {
		t.Fatalf("托管结果不是合法 JSON：%v（%s）", err, callRes.Content[0].Text)
	}
	if payload.Count != 0 || len(payload.Apps) != 0 {
		t.Errorf("空账本应给空清单：%s", callRes.Content[0].Text)
	}

	// 4) guixu_lan_scan：假邻居表出场，limit 语义在帧级同样成立。
	send(jsonrpcFrame{JSONRPC: "2.0", ID: 4, Method: "tools/call", Params: map[string]any{
		"name":      toolLanScan,
		"arguments": map[string]any{"limit": 8},
	}})
	mustResult(t, expect(4), &callRes)
	if callRes.IsError {
		t.Fatalf("局域网查询不该出错：%+v", callRes)
	}
	var lanPayload struct {
		Scanned   int  `json:"scanned"`
		Truncated bool `json:"truncated"`
		Devices   []struct {
			IP   string `json:"ip"`
			Name string `json:"name"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(callRes.Content[0].Text), &lanPayload); err != nil {
		t.Fatalf("局域网结果不是合法 JSON：%v（%s）", err, callRes.Content[0].Text)
	}
	if lanPayload.Scanned != 8 || !lanPayload.Truncated {
		t.Errorf("limit=8 应扫 8 截断：%+v", lanPayload)
	}
	if len(lanPayload.Devices) != 1 || lanPayload.Devices[0].IP != "192.168.50.1" ||
		lanPayload.Devices[0].Name != "router.home" {
		t.Errorf("假邻居没被发现：%+v", lanPayload.Devices)
	}

	// 5) guixu_portkill_prepare：授权文件缺席 → 指引错误（isError 信封，
	// 不是协议错误帧），且后端假件一次都没被摸到（闸先于查询）。
	send(jsonrpcFrame{JSONRPC: "2.0", ID: 5, Method: "tools/call", Params: map[string]any{
		"name":      toolPortkillPrepare,
		"arguments": map[string]any{"port": 12345},
	}})
	mustResult(t, expect(5), &callRes)
	if !callRes.IsError || len(callRes.Content) == 0 ||
		!strings.Contains(callRes.Content[0].Text, "开关当前关闭") {
		t.Fatalf("portkill 授权关着应给指引错误：%+v", callRes)
	}
	if rel.occupantsCalls != 0 {
		t.Errorf("授权闸关着就不该读端口表，got occupantsCalls=%d", rel.occupantsCalls)
	}

	reqW.Close() // 拆掉 server 侧读端，Listen 收尾
	if err := sc.Err(); err != nil && err != io.ErrClosedPipe {
		t.Errorf("管道异常：%v", err)
	}
}

func mustResult(t *testing.T, fr jsonrpcFrame, target any) {
	t.Helper()
	if len(fr.Result) == 0 {
		t.Fatalf("帧没有 result：%+v", fr)
	}
	if err := json.Unmarshal(fr.Result, target); err != nil {
		t.Fatalf("result 解析失败：%v", err)
	}
}

func jsonID(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	if i, ok := v.(int); ok {
		return float64(i)
	}
	return -1
}
