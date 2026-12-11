package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"guixu/internal/environment/detect"
)

// fakeEnv 是 envDetector 的假件：预置探测结果，不碰真 PATH 与真命令。
type fakeEnv struct {
	all     []detect.ToolInfo
	one     map[string]detect.ToolInfo
	oneErr  map[string]error
	allCall int
}

func (f *fakeEnv) All(context.Context) []detect.ToolInfo {
	f.allCall++
	return f.all
}

func (f *fakeEnv) One(_ context.Context, name string) (detect.ToolInfo, error) {
	if err, bad := f.oneErr[name]; bad {
		return detect.ToolInfo{}, err
	}
	info, ok := f.one[name]
	if !ok {
		return detect.ToolInfo{}, errors.New("未知工具: " + name)
	}
	return info, nil
}

func TestEnvcheckHandler(t *testing.T) {
	installed := detect.ToolInfo{Name: "git", Display: "Git", Status: detect.StatusInstalled, Version: "2.47.0", Path: `C:\Program Files\Git\cmd\git.exe`}
	stub := detect.ToolInfo{Name: "python", Status: detect.StatusStoreStub, Hint: "Microsoft Store 存根"}
	tests := []struct {
		name  string
		env   fakeEnv
		args  map[string]any
		want  []string // 期望出现的注册名（按序）
		isErr bool
		errAt string
	}{
		{
			name: "全表按注入序返回",
			env:  fakeEnv{all: []detect.ToolInfo{installed, stub}},
			args: map[string]any{},
			want: []string{"git", "python"},
		},
		{
			name: "单项精确查",
			env:  fakeEnv{one: map[string]detect.ToolInfo{"git": installed}},
			args: map[string]any{"name": "git"},
			want: []string{"git"},
		},
		{
			name:  "未知名报错带指引",
			env:   fakeEnv{},
			args:  map[string]any{"name": "nope"},
			isErr: true,
			errAt: "未知工具",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := tc.env
			h := envcheckHandler(&env)
			res, err := h(t.Context(), mcpCallReq(tc.args))
			if err != nil {
				t.Fatalf("handler 返回错误：%v", err)
			}
			text, err := resultText(res)
			if tc.isErr {
				if err == nil || !strings.Contains(err.Error(), tc.errAt) {
					t.Fatalf("期望含 %q 的错误，got %v", tc.errAt, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("不该出错：%s", text)
			}
			var payload struct {
				Count int              `json:"count"`
				Tools []map[string]any `json:"tools"`
			}
			if err := json.Unmarshal([]byte(text), &payload); err != nil {
				t.Fatalf("结果不是合法 JSON：%v", err)
			}
			if payload.Count != len(tc.want) || len(payload.Tools) != len(tc.want) {
				t.Fatalf("条数不对：%s", text)
			}
			for i, want := range tc.want {
				row := payload.Tools[i]
				if row["name"] != want {
					t.Errorf("第 %d 条应是 %s：%v", i, want, row)
				}
				for _, key := range []string{"status", "version", "path", "note"} {
					if _, has := row[key]; !has {
						t.Errorf("第 %d 条缺字段 %s（值空也要在场）", i, key)
					}
				}
			}
			// 状态词必须沿用 detect 口径，通道层不自造。
			if !tc.isErr && len(payload.Tools) > 1 {
				if got := payload.Tools[1]["status"]; got != string(detect.StatusStoreStub) {
					t.Errorf("store-stub 词被改写了：%v", got)
				}
				if got := payload.Tools[1]["note"]; got != "Microsoft Store 存根" {
					t.Errorf("hint 应折进 note：%v", got)
				}
			}
		})
	}
}

func TestEnvcheckToolDeclaration(t *testing.T) {
	tool := envcheckTool()
	if tool.Name != toolEnvcheck {
		t.Errorf("工具名不对：%s", tool.Name)
	}
	if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
		t.Error("envcheck 必须申报只读")
	}
}
