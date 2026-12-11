package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
)

// fakeRelease 是 portRelease 的假件：占用表、实况指纹、查杀结果全部注入，
// 并记调用账（授权闸/复核段的"没动手"要能断言）。
type fakeRelease struct {
	occupantsCalls int
	occ            []portOccupant
	occErr         error

	current      map[uint32]procFingerprint
	currentErr   map[uint32]error
	currentCalls int

	terminateCalls int
	terminated     map[uint32]procFingerprint
	killRes        procexec.Result
	killErr        error
}

func (f *fakeRelease) Occupants(port int) ([]portOccupant, error) {
	f.occupantsCalls++
	return f.occ, f.occErr
}

func (f *fakeRelease) Current(pid uint32) (procFingerprint, error) {
	f.currentCalls++
	if err, bad := f.currentErr[pid]; bad {
		return procFingerprint{PID: pid}, err
	}
	fp, ok := f.current[pid]
	if !ok {
		return procFingerprint{PID: pid}, errors.New("进程不存在")
	}
	return fp, nil
}

func (f *fakeRelease) Terminate(pid uint32, want procFingerprint) (procexec.Result, error) {
	f.terminateCalls++
	if f.terminated == nil {
		f.terminated = map[uint32]procFingerprint{}
	}
	f.terminated[pid] = want
	return f.killRes, f.killErr
}

// fakeClock 是 token 库的可拨时钟。
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// writeAccessFile 在 root 下写 state/mcp-access.json（raw 原样落盘）。
func writeAccessFile(t *testing.T, root, raw string) {
	t.Helper()
	dir := filepath.Join(root, accessDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 state 目录失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, accessFileName), []byte(raw), 0o600); err != nil {
		t.Fatalf("写授权文件失败：%v", err)
	}
}

func allowedDoc(v bool) string {
	return `{"` + spec.FeaturePortKill + `": ` + map[bool]string{true: "true", false: "false"}[v] + `}`
}

func TestPortkillAllowed(t *testing.T) {
	tests := []struct {
		name    string
		write   *string // nil = 不建文件
		wantOK  bool
		wantWhy string
	}{
		{"缺文件默认全关", nil, false, "不存在"},
		{"键为 true 放行", new(allowedDoc(true)), true, ""},
		{"键为 false 拒", new(allowedDoc(false)), false, "false"},
		{"空对象缺键拒", new(`{}`), false, "没有"},
		{"未知键整体拒读", new(`{"portkill": true, "everything": true}`), false, "未知键"},
		{"值非布尔拒", new(`{"portkill": "yes"}`), false, "不是布尔"},
		{"坏 JSON 拒", new(`{"portkill":`), false, "不是合法 JSON"},
		{"尾部垃圾拒", new(`{"portkill": true} {"portkill": true}`), false, "尾部"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.write != nil {
				writeAccessFile(t, root, *tc.write)
			}
			ok, why := portkillAllowed(root)
			if ok != tc.wantOK {
				t.Fatalf("裁决应为 %v，got %v（why=%s）", tc.wantOK, ok, why)
			}
			if !ok && !strings.Contains(why, tc.wantWhy) {
				t.Errorf("拒绝归因应含 %q，got %q", tc.wantWhy, why)
			}
		})
	}
}

func TestPortkillAllowedDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, accessDirName, accessFileName), 0o700); err != nil {
		t.Fatalf("建冒名目录失败：%v", err)
	}
	if ok, why := portkillAllowed(root); ok || !strings.Contains(why, "不是常规文件") {
		t.Errorf("目录冒充授权文件必须拒，got ok=%v why=%q", ok, why)
	}
}

func TestKillTokensIssueConsume(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.Local)}
	s := newKillTokens(portkillTokenTTL, clk.Now)

	t.Run("一次性", func(t *testing.T) {
		id, err := s.Issue(8443, 100, `C:\app\a.exe`, 123)
		if err != nil {
			t.Fatalf("发放失败：%v", err)
		}
		if tok, valid, why := s.Consume(id); !valid {
			t.Fatalf("首用应放行：%s", why)
		} else if tok.pid != 100 {
			t.Fatalf("令牌绑错目标：%+v", tok)
		}
		if _, valid, why := s.Consume(id); valid || !strings.Contains(why, "已被使用") {
			t.Fatalf("复用应拒并归因已使用，got valid=%v why=%q", valid, why)
		}
	})

	t.Run("过期", func(t *testing.T) {
		id, _ := s.Issue(8443, 101, `C:\app\b.exe`, 456)
		clk.Advance(portkillTokenTTL + time.Second)
		if _, valid, why := s.Consume(id); valid || !strings.Contains(why, "已过期") {
			t.Fatalf("过期应拒并归因过期，got valid=%v why=%q", valid, why)
		}
		if _, valid, _ := s.Consume(id); valid {
			t.Fatal("过期销毁后再消费不得放行")
		}
	})

	t.Run("不存在", func(t *testing.T) {
		if _, valid, why := s.Consume("deadbeef"); valid || !strings.Contains(why, "不存在") {
			t.Fatalf("野 token 应归因不存在，got valid=%v why=%q", valid, why)
		}
	})

	t.Run("消费即作废", func(t *testing.T) {
		// 消费成功后即便复核段中止，令牌也不得返还重放（见 execute 专项）。
		id, _ := s.Issue(9, 102, `C:\app\c.exe`, 789)
		if _, valid, _ := s.Consume(id); !valid {
			t.Fatal("首用应放行")
		}
		if s.Pending() != 0 {
			t.Errorf("消费后在途应清零，got %d", s.Pending())
		}
	})
}

func TestPortkillPrepareRequiresAccess(t *testing.T) {
	root := t.TempDir() // 无授权文件
	rel := &fakeRelease{}
	h := portkillPrepareHandler(root, rel, newKillTokens(portkillTokenTTL, nil))
	res, err := h(t.Context(), mcpCallReq(map[string]any{"port": 12345}))
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text, err := resultText(res)
	if err == nil {
		t.Fatalf("未授权必须走错误信封，got %s", text)
	}
	if !strings.Contains(err.Error(), "未获机主授权") || !strings.Contains(err.Error(), accessFileName) {
		t.Errorf("指引错误要说明授权文件路径：%v", err)
	}
	if rel.occupantsCalls != 0 {
		t.Errorf("闸关着不该读端口表：%d 次", rel.occupantsCalls)
	}
}

// goodPid 是常规可杀目标的指纹数据。
func goodPid() procFingerprint {
	return procFingerprint{PID: 4321, Path: `C:\srv\app.exe`, Created: epochFileTimeOffset + 1_700_000_000_000_000}
}

func TestPortkillPreparePayload(t *testing.T) {
	root := t.TempDir()
	writeAccessFile(t, root, allowedDoc(true))
	own := goodPid()
	protected := procFingerprint{PID: 4, Deny: "系统、自身或未知进程"}
	selfExe, err := os.Executable()
	if err != nil {
		t.Skipf("测试环境拿不到自身路径：%v", err)
	}
	other := procFingerprint{PID: 9999, Path: selfExe, Created: own.Created + 1}
	rel := &fakeRelease{occ: []portOccupant{
		{Fingerprint: own, Endpoints: []occupantEndpoint{{Protocol: "TCP", Local: "0.0.0.0:8443", State: "listen"}}},
		{Fingerprint: protected},
		{Fingerprint: other},
	}}
	h := portkillPrepareHandler(root, rel, newKillTokens(portkillTokenTTL, nil))
	res, _ := h(t.Context(), mcpCallReq(map[string]any{"port": 8443}))
	text, err := resultText(res)
	if err != nil {
		t.Fatalf("授权已开还出错：%s", text)
	}
	var payload struct {
		Port         int `json:"port"`
		Count        int `json:"count"`
		TokensIssued int `json:"tokensIssued"`
		Occupants    []struct {
			PID          uint32 `json:"pid"`
			Killable     bool   `json:"killable"`
			ConfirmToken string `json:"confirmToken"`
			DenyReason   string `json:"denyReason"`
		} `json:"occupants"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("结果不是合法 JSON：%v", err)
	}
	if payload.Port != 8443 || payload.Count != 3 || payload.TokensIssued != 1 {
		t.Fatalf("清单裁决不对：%s", text)
	}
	if !payload.Occupants[0].Killable || payload.Occupants[0].ConfirmToken == "" {
		t.Errorf("常规目标应发 token：%+v", payload.Occupants[0])
	}
	if payload.Occupants[1].Killable || !strings.Contains(payload.Occupants[1].DenyReason, "系统") {
		t.Errorf("pid≤4 应永久拒杀：%+v", payload.Occupants[1])
	}
	if payload.Occupants[2].Killable || !strings.Contains(payload.Occupants[2].DenyReason, "归墟自身") {
		t.Errorf("同自身 exe 的其它实例应拒杀：%+v", payload.Occupants[2])
	}
}

func TestPortkillPreparePortValidation(t *testing.T) {
	root := t.TempDir()
	writeAccessFile(t, root, allowedDoc(true))
	rel := &fakeRelease{}
	h := portkillPrepareHandler(root, rel, newKillTokens(portkillTokenTTL, nil))

	t.Run("无占用是事实不是错误", func(t *testing.T) {
		res, _ := h(t.Context(), mcpCallReq(map[string]any{"port": 59997}))
		text, err := resultText(res)
		if err != nil {
			t.Fatalf("空占用应正常回执：%s", text)
		}
		if !strings.Contains(text, "无进程占用") {
			t.Errorf("回执要说清无占用：%s", text)
		}
	})
	t.Run("端口越界拒", func(t *testing.T) {
		res, _ := h(t.Context(), mcpCallReq(map[string]any{"port": 70000}))
		if !res.IsError {
			t.Error("port=70000 必须报端口非法")
		}
	})
	t.Run("缺参数拒", func(t *testing.T) {
		res, _ := h(t.Context(), mcpCallReq(map[string]any{}))
		if !res.IsError {
			t.Error("缺 port 必须报错")
		}
	})
}

// prepareThenToken 走一遍 prepare 并取出第一枚 token（多测试共用）。
func prepareThenToken(t *testing.T, root string, rel *fakeRelease, s *killTokens) string {
	t.Helper()
	res, _ := portkillPrepareHandler(root, rel, s)(t.Context(), mcpCallReq(map[string]any{"port": 8443}))
	text, err := resultText(res)
	if err != nil {
		t.Fatalf("prepare 失败：%s", text)
	}
	var payload struct {
		Occupants []struct {
			ConfirmToken string `json:"confirmToken"`
		} `json:"occupants"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil || len(payload.Occupants) == 0 ||
		payload.Occupants[0].ConfirmToken == "" {
		t.Fatalf("没拿到 token：%s（err=%v）", text, err)
	}
	return payload.Occupants[0].ConfirmToken
}

func authorizedRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeAccessFile(t, root, allowedDoc(true))
	return root
}

func TestPortkillExecuteHappyPath(t *testing.T) {
	root := authorizedRoot(t)
	fp := goodPid()
	rel := &fakeRelease{
		occ:     []portOccupant{{Fingerprint: fp, Endpoints: []occupantEndpoint{{Protocol: "TCP", Local: "0.0.0.0:8443"}}}},
		current: map[uint32]procFingerprint{fp.PID: fp},
		killRes: procexec.Killed,
	}
	tokens := newKillTokens(portkillTokenTTL, nil)
	tok := prepareThenToken(t, root, rel, tokens)

	res, _ := portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	text, err := resultText(res)
	if err != nil {
		t.Fatalf("execute 失败：%s", text)
	}
	var payload resultPayload
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("结果不是合法 JSON：%v", err)
	}
	if payload["ok"] != true || rel.terminateCalls != 1 {
		t.Fatalf("该杀的要杀成：%s", text)
	}
	if got := rel.terminated[fp.PID]; got.Path != fp.Path || got.Created != fp.Created {
		t.Errorf("平台复核收到的指纹应与签发一致：%+v", got)
	}
}

func TestPortkillExecuteFingerprintMismatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current procFingerprint
		want    string
	}{
		{"路径已变（PID 复用）", procFingerprint{PID: 4321, Path: `C:\other\evil.exe`, Created: goodPid().Created}, "路径已变"},
		{"启动时间已变（同路径换世）", procFingerprint{PID: 4321, Path: `C:\srv\app.exe`, Created: goodPid().Created + 7}, "启动时间已变"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := authorizedRoot(t)
			fp := goodPid()
			rel := &fakeRelease{
				occ:     []portOccupant{{Fingerprint: fp}},
				current: map[uint32]procFingerprint{fp.PID: tc.current},
			}
			tokens := newKillTokens(portkillTokenTTL, nil)
			tok := prepareThenToken(t, root, rel, tokens)

			res, _ := portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
			_, err := resultText(res)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("指纹不符要中止并说明现场已变，err=%v", err)
			}
			if rel.terminateCalls != 0 {
				t.Error("指纹不符就不许碰查杀")
			}
			if tokens.Pending() != 0 {
				t.Error("中止也要消耗令牌（防重放）")
			}
		})
	}
}

func TestPortkillExecuteTargetGone(t *testing.T) {
	root := authorizedRoot(t)
	fp := goodPid()
	rel := &fakeRelease{
		occ:        []portOccupant{{Fingerprint: fp}},
		currentErr: map[uint32]error{fp.PID: errors.New("进程不存在")},
	}
	tokens := newKillTokens(portkillTokenTTL, nil)
	tok := prepareThenToken(t, root, rel, tokens)

	res, _ := portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	_, err := resultText(res)
	if err == nil || !strings.Contains(err.Error(), "已安全中止") {
		t.Fatalf("目标消失要安全中止（err=%v）", err)
	}
	if rel.terminateCalls != 0 {
		t.Error("核不了身就不许碰查杀")
	}
}

func TestPortkillExecuteOnceOnly(t *testing.T) {
	root := authorizedRoot(t)
	fp := goodPid()
	rel := &fakeRelease{
		occ:     []portOccupant{{Fingerprint: fp}},
		current: map[uint32]procFingerprint{fp.PID: fp},
		killRes: procexec.Killed,
	}
	tokens := newKillTokens(portkillTokenTTL, nil)
	tok := prepareThenToken(t, root, rel, tokens)

	ex := portkillExecuteHandler(root, rel, tokens)
	if res, _ := ex(t.Context(), mcpCallReq(map[string]any{"token": tok})); res.IsError {
		t.Fatal("首用应成功")
	}
	res, _ := ex(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	_, err := resultText(res)
	if err == nil || !strings.Contains(err.Error(), "已被使用") {
		t.Fatalf("重放必须归因已使用，err=%v", err)
	}
	if rel.terminateCalls != 1 {
		t.Errorf("重放不得再杀一次：%d", rel.terminateCalls)
	}
}

func TestPortkillExecuteExpired(t *testing.T) {
	root := authorizedRoot(t)
	fp := goodPid()
	clk := &fakeClock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.Local)}
	rel := &fakeRelease{
		occ:     []portOccupant{{Fingerprint: fp}},
		current: map[uint32]procFingerprint{fp.PID: fp},
	}
	tokens := newKillTokens(portkillTokenTTL, clk.Now)
	tok := prepareThenToken(t, root, rel, tokens)

	clk.Advance(portkillTokenTTL + time.Second)
	res, _ := portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	_, err := resultText(res)
	if err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("过期令牌要归因过期，err=%v", err)
	}
	if rel.terminateCalls != 0 {
		t.Error("过期令牌不得触发查杀")
	}
}

func TestPortkillExecuteGateOffKeepsToken(t *testing.T) {
	root := authorizedRoot(t)
	fp := goodPid()
	rel := &fakeRelease{
		occ:     []portOccupant{{Fingerprint: fp}},
		current: map[uint32]procFingerprint{fp.PID: fp},
	}
	tokens := newKillTokens(portkillTokenTTL, nil)
	tok := prepareThenToken(t, root, rel, tokens)

	// 机主撤权：删掉授权文件，正在途的令牌不得被无权通道烧掉。
	if err := os.RemoveAll(filepath.Join(root, accessDirName)); err != nil {
		t.Fatalf("撤权失败：%v", err)
	}
	res, _ := portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	_, err := resultText(res)
	if err == nil || !strings.Contains(err.Error(), "未获机主授权") || !strings.Contains(err.Error(), "未消耗任何令牌") {
		t.Fatalf("闸关要指引错误并明说没烧令牌（err=%v）", err)
	}
	if tokens.Pending() != 1 {
		t.Errorf("令牌应还在途，got %d", tokens.Pending())
	}
	// 重新授权后同枚令牌仍可消费（现场没变的话）。
	writeAccessFile(t, root, allowedDoc(true))
	rel.killRes = procexec.Killed
	res, _ = portkillExecuteHandler(root, rel, tokens)(t.Context(), mcpCallReq(map[string]any{"token": tok}))
	if res.IsError {
		text, _ := resultText(res)
		t.Fatalf("重新授权后在途令牌应可用（err=%v）", text)
	}
}

func TestPortkillHardDenySelf(t *testing.T) {
	own, err := os.Executable()
	if err != nil {
		t.Skipf("拿不到自身路径：%v", err)
	}
	if reason := portkillHardDeny(procFingerprint{PID: uint32(os.Getpid()) + 1, Path: own, Created: 1}); !strings.Contains(reason, "归墟自身") {
		t.Errorf("同自身 exe 必须拒杀，got %q", reason)
	}
	if reason := portkillHardDeny(procFingerprint{PID: 2, Path: `C:\x\x.exe`, Created: 1}); !strings.Contains(reason, "系统核心") {
		t.Errorf("pid≤4 必须拒杀，got %q", reason)
	}
	if reason := portkillHardDeny(procFingerprint{PID: 1234, Path: "", Created: 0, Deny: "打不开查询句柄"}); reason == "" {
		t.Error("平台红线拒批原因要原样带出")
	}
}

func TestFileTimeText(t *testing.T) {
	tests := []struct {
		name  string
		ticks uint64
		want  string // "" = 只要非空且是合法 RFC3339
	}{
		{"零值读不到", 0, ""},
		{"早于 Unix 纪元不折", epochFileTimeOffset - 1, ""},
		{"纪元整点", epochFileTimeOffset, "RFC"},
		{"纪元后一秒", epochFileTimeOffset + 10_000_000, "RFC"},
	}
	for _, tc := range tests {
		got := fileTimeText(tc.ticks)
		switch tc.want {
		case "":
			if got != "" {
				t.Errorf("fileTimeText(%d) 应为空串，got %q", tc.ticks, got)
			}
		case "RFC":
			if _, err := time.Parse(time.RFC3339, got); got == "" || err != nil {
				t.Errorf("fileTimeText(%d) 应是合法 RFC3339，got %q err=%v", tc.ticks, got, err)
			}
		}
	}
}
