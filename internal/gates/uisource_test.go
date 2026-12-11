package gates

import (
	"strings"
	"testing"
)

// 这条判据也必须先证明自己抓得住红（红线 D8）。
//
// 它第一次跑就抓到了真东西：`internal/ui/home.go` 里有一份与
// `engine.HumanBytes` 逐字重复的 `humanBytes`。修法是**把唯一实现挪到
// 依赖图下方**（`ledger.SizeText`），而不是给界面开例外 ——
// 开例外等于承认可以有两份，下一份就不远了（红线 F9）。

func TestUINumericSingleSourceCatchesUnitLiteral(t *testing.T) {
	withTempFile(t, "internal/ui/zzsize.go",
		"package ui\n\nfunc zzFmt(n int64) string { return \"MB\" + string(rune(n)) }\n")
	r := UINumericSingleSource()
	if r.OK || r.Skipped {
		t.Fatalf("界面里出现单位字面量没被抓：%s", r.String())
	}
	if !strings.Contains(r.Message, "internal/ui") {
		t.Errorf("红字没说清是谁犯的：%s", r.Message)
	}
}

func TestUINumericSingleSourceCatchesSelfConversion(t *testing.T) {
	withTempFile(t, "internal/ui/zzconv.go",
		"package ui\n\nfunc zzMiB(n int64) int64 { return n / (1 << 20) }\n")
	r := UINumericSingleSource()
	if r.OK || r.Skipped {
		t.Fatalf("界面自己换算单位没被抓：%s", r.String())
	}
}

func TestUINumericSingleSourceCatchesURLBuild(t *testing.T) {
	withTempFile(t, "internal/ui/zzurl.go",
		"package ui\n\nfunc zzRepo() string { return \"https://github.com/\" + \"x\" }\n")
	r := UINumericSingleSource()
	if r.OK || r.Skipped {
		t.Fatalf("界面自己拼 URL 没被抓：%s", r.String())
	}
	if !strings.Contains(r.Message, "地址") {
		t.Errorf("红字没说清是 URL 那条：%s", r.Message)
	}
}

// 干净现场必须绿（否则上面三条是"永远红"凑出来的）。
func TestUINumericSingleSourceAllowsCleanUI(t *testing.T) {
	if r := UINumericSingleSource(); !r.OK {
		t.Fatalf("界面本来是干净的却被判红（会把人逼成关判据）：%s", r.String())
	}
}

// 注释里提单位不算违规（红线 F8：AST 判，不看原始文本）。
func TestUINumericSingleSourceIgnoresComments(t *testing.T) {
	withTempFile(t, "internal/ui/zzcomment.go",
		"package ui\n\n// 这一行显示 MiB，数值由后端 ledger.SizeText 算好。\nfunc zzNoUnits() {}\n")
	if r := UINumericSingleSource(); !r.OK {
		t.Errorf("只有注释提到 MiB 就被判红：%s", r.String())
	}
}
