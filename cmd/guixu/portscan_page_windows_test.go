package main

import (
	"context"
	"strings"
	"testing"
	"time"

	winport "guixu/internal/platform/windows"
)

func TestPortScanInputsValid(t *testing.T) {
	cases := []struct{ target, ports string }{
		{"127.0.0.1", "80,443"},
		{" 192.168.1.10 ", "8000-8002"},
		{"example.com", "22"},
		{"::1", "80"}, // 裸 IPv6 字面量合法
	}
	for _, c := range cases {
		target, ports, err := portScanInputs(c.target, c.ports)
		if err != nil {
			t.Errorf("portScanInputs(%q, %q) 报错: %v", c.target, c.ports, err)
			continue
		}
		if target != strings.TrimSpace(c.target) || len(ports) == 0 {
			t.Errorf("portScanInputs(%q, %q) 结果异常: %q %v", c.target, c.ports, target, ports)
		}
	}
}

func TestPortScanInputsRejects(t *testing.T) {
	cases := []struct{ why, target, ports string }{
		{"空目标", "", "80"},
		{"目标带网段", "192.168.1.0/24", "80"},
		{"目标带端口", "127.0.0.1:80", "80"},
		{"目标带空格", "127.0.0.1 80", "80"},
		{"端口越界", "127.0.0.1", "65536"},
		{"端口为空", "127.0.0.1", ""},
	}
	for _, c := range cases {
		if _, _, err := portScanInputs(c.target, c.ports); err == nil {
			t.Errorf("%s：应当报错却成功（target=%q ports=%q）", c.why, c.target, c.ports)
		}
	}
}

func TestPortScanRunStatus(t *testing.T) {
	if got := portScanRunStatus(context.Canceled); got != "已停止" {
		t.Errorf("取消话术: %q", got)
	}
	if got := portScanRunStatus(context.DeadlineExceeded); got != "时间上限已到" {
		t.Errorf("超时话术: %q", got)
	}
	if got := portScanRunStatus(nil); got != "探测完成" {
		t.Errorf("完成话术: %q", got)
	}
	if got := portScanRunStatus(errPortScanStub); got != "探测失败：stub" {
		t.Errorf("其它错误应如实带原文: %q", got)
	}
}

var errPortScanStub = stubError("stub")

type stubError string

func (e stubError) Error() string { return string(e) }

func TestPortScanClipboard(t *testing.T) {
	rows := []winport.PortResult{
		{Port: 22, Status: winport.PortOpen, Service: "ssh", Latency: 3 * time.Millisecond},
		{Port: 54321, Status: winport.PortOpen, Latency: 4 * time.Millisecond},
	}
	text := portScanClipboard("127.0.0.1 · 2 个端口", rows)
	for _, want := range []string{"22", "ssh", "54321", "未名服务", "开放"} {
		if !strings.Contains(text, want) {
			t.Errorf("复制文本缺 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "closed") || strings.Contains(text, "timeout") {
		t.Errorf("复制文本混入未开放端口：\n%s", text)
	}
}
