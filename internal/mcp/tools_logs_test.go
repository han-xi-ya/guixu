package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeWindowLog 在假数据根里铺一天日志（内容与真文件同谱：时刻 + 事件词）。
func writeWindowLog(t *testing.T, root, date, content string) {
	t.Helper()
	dir := filepath.Join(root, logDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 logs 目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, logFilePrefix+date+logFileSuffix), []byte(content), 0o600); err != nil {
		t.Fatalf("写日志失败：%v", err)
	}
}

func callLogs(t *testing.T, root string, args map[string]any) (resultPayload, error) {
	t.Helper()
	res, err := logsHandler(root)(t.Context(), mcpCallReq(args))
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

const sampleLog = `2026-12-11T09:00:00+08:00 opened
2026-12-11T09:05:00+08:00 hidden
2026-12-11T09:10:00+08:00 restored
2026-12-11T09:20:00+08:00 closed
2026-12-11T10:00:00+08:00 opened
`

func TestLogRead(t *testing.T) {
	const day = "2026-12-11"
	tests := []struct {
		name  string
		args  map[string]any
		check func(t *testing.T, p resultPayload)
		errAt string
		prep  bool // 是否铺日志文件
	}{
		{"整日回读", map[string]any{"date": day}, func(t *testing.T, p resultPayload) {
			if p["total"].(float64) != 5 || p["matched"].(float64) != 5 || p["truncated"].(bool) {
				t.Errorf("五行应全量返回：%v", p)
			}
			lines := p["lines"].([]any)
			if len(lines) != 5 || !strings.HasSuffix(lines[4].(string), "opened") {
				t.Errorf("行内容与次序不对：%v", lines)
			}
		}, "", true},
		{"level 过滤事件词", map[string]any{"date": day, "level": "closed"}, func(t *testing.T, p resultPayload) {
			if p["matched"].(float64) != 1 {
				t.Fatalf("closed 应命中一行：%v", p)
			}
			if !strings.HasSuffix(p["lines"].([]any)[0].(string), "closed") {
				t.Errorf("命中的不是 closed：%v", p["lines"])
			}
		}, "", true},
		{"keyword 子串（忽略大小写）", map[string]any{"date": day, "keyword": "09:1"}, func(t *testing.T, p resultPayload) {
			if p["matched"].(float64) != 1 {
				t.Errorf("09:1* 应只命中 09:10 一行：%v", p["matched"])
			}
		}, "", true},
		{"tail 截尾如实标注", map[string]any{"date": day, "tail": 2}, func(t *testing.T, p resultPayload) {
			if !p["truncated"].(bool) || p["returned"].(float64) != 2 || p["matched"].(float64) != 5 {
				t.Errorf("应只留末 2 行并标截断：%v", p)
			}
			lines := p["lines"].([]any)
			if !strings.HasSuffix(lines[1].(string), "opened") || !strings.HasSuffix(lines[0].(string), "closed") {
				t.Errorf("截的是尾巴（最后 2 行）：%v", lines)
			}
		}, "", true},
		{"过滤无命中要说清", map[string]any{"date": day, "level": "restored", "keyword": "zzz"}, func(t *testing.T, p resultPayload) {
			if p["matched"].(float64) != 0 || !strings.Contains(p["note"].(string), "没有行命中") {
				t.Errorf("有内容但无命中要给说明：%v", p)
			}
		}, "", true},
		{"未知事件词拒", map[string]any{"date": day, "level": "error"}, nil, "只认窗口事件词", true},
		{"坏日期格式拒", map[string]any{"date": "2026-1-2"}, nil, "YYYY-MM-DD", true},
		{"日期试图越目录拒", map[string]any{"date": "../../etc/passwd"}, nil, "YYYY-MM-DD", true},
		{"缺那天的文件如实说", map[string]any{"date": "2026-01-01"}, nil, "不存在", true},
		{"没有日志目录不是崩溃", map[string]any{"date": day}, nil, "日志目录不可用", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.prep {
				writeWindowLog(t, root, day, sampleLog)
			}
			payload, err := callLogs(t, root, tc.args)
			if tc.errAt != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errAt) {
					t.Fatalf("错误应含 %q，got %v", tc.errAt, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该出错：%v", err)
			}
			tc.check(t, payload)
		})
	}
}

func TestLogReadDefaultDateIsToday(t *testing.T) {
	root := t.TempDir()
	today := time.Now().Format(time.DateOnly)
	writeWindowLog(t, root, today, "2026-12-12T08:00:00+08:00 opened\n")
	payload, err := callLogs(t, root, map[string]any{})
	if err != nil {
		t.Fatalf("默认读今天不该出错：%v", err)
	}
	if payload["date"] != today || payload["file"] != logFilePrefix+today+logFileSuffix {
		t.Errorf("默认日期不对：%v", payload)
	}
}

func TestLogReadTailClampNote(t *testing.T) {
	root := t.TempDir()
	day := "2026-12-11"
	writeWindowLog(t, root, day, sampleLog)
	payload, err := callLogs(t, root, map[string]any{"date": day, "tail": 99999})
	if err != nil {
		t.Fatalf("不该出错：%v", err)
	}
	if payload["returned"].(float64) > logTailMax || !strings.Contains(payload["note"].(string), "钳到上限") {
		t.Errorf("超上限要钳住并标注：%v", payload["note"])
	}
}

func TestLogReadRejectsIrregularFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, logDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 目录冒充日志文件（名字合规）——必须拒。
	if err := os.Mkdir(filepath.Join(dir, logFilePrefix+"2026-12-11"+logFileSuffix), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := callLogs(t, root, map[string]any{"date": "2026-12-11"})
	if err == nil || !strings.Contains(err.Error(), "不是常规文件") {
		t.Fatalf("目录冒充日志必须拒读，got %v", err)
	}
}
