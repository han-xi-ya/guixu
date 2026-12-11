package engine

import (
	"os"
	"strings"
	"testing"

	"guixu/internal/spec"
)

func readFileForTest(name string) (string, error) {
	b, err := os.ReadFile(name)
	return string(b), err
}

// 判据：引擎不认识任何具体软件名 / 命令号 / 窗口类名。
// 全是从 spec 读 —— 加一家只填数据。
func TestActionEngineHasNoHardcodedFacts(t *testing.T) {
	src, err := readFileForTest("action.go")
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(src)
	for _, banned := range []string{
		"airsnip", "40001", "40003", "airsnip.overlay", "airsnip.settings",
		"frpc", "flclash", "nanazip", "openidea",
	} {
		if strings.Contains(lower, strings.ToLower(banned)) {
			t.Errorf("action.go 里硬编码了 %q —— 那是 spec 的数据，不是引擎的逻辑", banned)
		}
	}
}

func TestActionOutcomesAreDistinct(t *testing.T) {
	// 四档结果必须是四个不同的值 —— 折成"成功/失败"就会丢掉该怎么补救的信息。
	all := []ActionOutcome{ActionDelivered, ActionUnprovable, ActionNotRunning, ActionProofTimeout, ActionNoSuchAction}
	seen := map[ActionOutcome]bool{}
	for _, o := range all {
		if seen[o] {
			t.Errorf("结果档位重复：%s", o)
		}
		seen[o] = true
	}
	if ActionDelivered.OK() != true || ActionUnprovable.OK() != true {
		t.Error("已送达 / 无法证实 应算成功")
	}
	if ActionNotRunning.OK() || ActionProofTimeout.OK() || ActionNoSuchAction.OK() {
		t.Error("未运行 / 复探超时 / 无此动作 不该算成功")
	}
}

func TestActionByVerbUsesSpecData(t *testing.T) {
	// 造一份假 spec（不用真实软件名）—— 动作从数据来，引擎按动词查。
	s := spec.Spec{
		ID: "test-fixture",
		Actions: []spec.Action{
			{Verb: "alpha", Label: "甲", CommandID: 111, ProofClass: "class.alpha"},
			{Verb: "beta", Label: "乙", CommandID: 222, ProofClass: "class.beta", FocusProof: true},
		},
	}
	if !SpecSupportsAction(s, "alpha") || !SpecSupportsAction(s, "BETA") {
		t.Error("动词查询应大小写不敏感")
	}
	if SpecSupportsAction(s, "gamma") {
		t.Error("没声明的动词不该查到")
	}
	if got := ActionHint(s); !strings.Contains(got, "甲") || !strings.Contains(got, "乙") {
		t.Errorf("动作提示缺项：%q", got)
	}
	if got := ActionHint(spec.Spec{ID: "empty"}); !strings.Contains(got, "没有声明") {
		t.Errorf("空动作清单应明说：%q", got)
	}
}

func TestRunActionNoSuchAction(t *testing.T) {
	// 没声明的动词必须明确拒绝，不许静默当成成功。
	r := RunAction(spec.Spec{ID: "fixture"}, "nope", 0)
	if r.Outcome != ActionNoSuchAction || r.OK() {
		t.Errorf("期望 no-such-action，实际 %+v", r)
	}
}

func TestRunActionNotRunning(t *testing.T) {
	// 不存在的窗口类名 ⇒ 明确"未运行"，不是复探超时。
	s := spec.Spec{
		ID:      "fixture",
		Process: spec.ProcessRule{WindowClass: "guixu-no-such-class-2026"},
		Actions: []spec.Action{{Verb: "x", Label: "测试", CommandID: 1, ProofClass: "also-missing"}},
	}
	// 判据里压缩超时，避免 CI 慢
	old := messageWindowWait
	messageWindowWait = 60 * 1e6 // 60ms
	defer func() { messageWindowWait = old }()
	r := RunAction(s, "x", 0)
	if r.Outcome != ActionNotRunning {
		t.Errorf("期望 not-running，实际 %+v（%s）", r.Outcome, r.String())
	}
}
