package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 这组判据钉住 engine.go 头注里承诺的三条纪律：
//  1. 七个位不许有空位（SlotOwners 与 Slots 一一对应）
//  2. 有意不做的位必须**诚实报未实现**，不许假成功
//  3. 更新检查的三种结果不许混
//  4. 引擎里不许硬编码软件名

// 判据 1：七个位与 SlotOwners 一一对应。
func TestSlotInventory(t *testing.T) {
	if len(Slots) != 7 {
		t.Errorf("位数量=%d，期望 7", len(Slots))
	}
	if len(SlotOwners) != len(Slots) {
		t.Errorf("SlotOwners=%d，Slots=%d，必须一一对应", len(SlotOwners), len(Slots))
	}
	for _, s := range Slots {
		if _, ok := SlotOwners[s]; !ok {
			t.Errorf("位 %s 在清单上但 SlotOwners 里没有（空位）", s)
		}
	}
	seen := map[Slot]bool{}
	for s := range SlotOwners {
		seen[s] = true
	}
	for _, s := range Slots {
		if !seen[s] {
			t.Errorf("SlotOwners 里有多余的位 %s", s)
		}
	}
}

// 判据 2：取数失败不许假成功。
//
// 装位现在从上游取数，这条判据检查：
//   - 取不到可信清单 ⇒ 必须失败（不许凭空成功），且**说清为什么**（红线 A1）；
//   - 失败之后归墟家里必须还是空的（红线 B2：不许有中间态）；
//
// 这条判据**不联网**：指一个必然拒连的本机端口当上游地址，验的就是"取不到数时
// 的诚实"。（正常链路的验证在 host_test.go，用本地 httptest 造上游。）
func TestInstallFailureIsHonest(t *testing.T) {
	own := t.TempDir()
	s, ok := spec.Get("airsnip")
	if !ok {
		t.Fatal("airsnip 的 spec 没登记，这条判据无从跑")
	}
	h := &Host{
		OwnRoot: own,
		Art:     &artifact.Client{APIBaseURL: "http://127.0.0.1:9", Mirrors: []string{""}, ListTimeout: 2 * time.Second},
	}
	err := HostSlot{H: h}.Install(s.ID, "")
	if err == nil {
		t.Fatal("上游都连不上，装位却返回了成功 —— 那是假成功")
	}
	if !strings.Contains(err.Error(), "连不上") && !strings.Contains(err.Error(), "上游") {
		t.Errorf("错误没说清失败在哪一段（红线 A1）: %q", err.Error())
	}
	if entries, derr := os.ReadDir(dataroot.VersionsDirIn(own)); derr == nil && len(entries) > 0 {
		t.Errorf("装失败却在落位树里留下了东西（红线 B2 中间态）：%v", entries)
	}
	if _, derr := os.Stat(ledger.OwnLedgerPath(own)); !os.IsNotExist(derr) {
		t.Error("装失败却写了账")
	}
}

// 判据 3：更新检查的四种结果**可区分**，失败不许折成"没有新版"（红线 A2）。
func TestUpdateKindsAreDistinct(t *testing.T) {
	kinds := []UpdateKind{UpdateUnsupported, UpdateNone, UpdateAvailable, UpdateFailed}
	seen := map[string]bool{}
	for _, k := range kinds {
		if seen[k.String()] {
			t.Errorf("两种结果用了同一个文案: %s", k.String())
		}
		seen[k.String()] = true
	}
	if len(seen) != 4 {
		t.Errorf("结果文案只有 %d 种，期望 4", len(seen))
	}

	failed := NewUpdateFailed("网络不通")
	if failed.Kind != UpdateFailed {
		t.Errorf("失败被折成了 %s —— 那是把不知道包装成知道", failed.Kind)
	}
	if failed.Kind == UpdateNone {
		t.Error("取数失败绝不能等于'已是最新'")
	}

	if _, err := NewUpdateAvailable(""); err == nil {
		t.Fatal("'有新版'却没给版本号，应报错（不许出半条结果）")
	}
}

// 判据 4：版本号比较必须按**数值**，不是字典序。
//
// 这是实测坑：旧实现有 0.9.3 和 0.14.0，字典序会得出 "0.9.3 > 0.14.0" —— 判据错了结论就错。
func TestVersionCompareIsNumeric(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.9.3", "0.14.0", -1},
		{"v0.14.0", "0.14.0", 0},
		{"2.0.0-beta.16", "2.0.0", -1}, // 正式版 > 预发布版
		{"1.0", "1.0.0", 0},            // 短的补 0
	}
	for _, c := range cases {
		got, err := CompareVersions(c.a, c.b)
		if err != nil {
			t.Errorf("CompareVersions(%q,%q) 出错: %v", c.a, c.b, err)
			continue
		}
		if got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d，期望 %d", c.a, c.b, got, c.want)
		}
	}
}

// 判据 4b：主干尾部直接缀字母版次的写法（实测 keyviz 2.0.0a3、1.0.0b2、0.14.0rc1）
// 必须**读得开也比得动**：数字留在主干，字母缀算预发布标记，正式版仍大于预发布版。
// 读不开就会一路退化成"检查失败"与字典序排序（远端版本面因此说假话）。
func TestVersionParseAlphaSuffix(t *testing.T) {
	for _, tc := range []struct {
		raw, norm, pre string
		core           []int
	}{
		{"v2.0.0a3", "2.0.0a3", "a3", []int{2, 0, 0}},
		{"1.0.0b2", "1.0.0b2", "b2", []int{1, 0, 0}},
		{"0.14.0rc1", "0.14.0rc1", "rc1", []int{0, 14, 0}},
		{"v2.0.0a", "2.0.0a", "a", []int{2, 0, 0}},
	} {
		v, err := ParseVersion(tc.raw)
		if err != nil {
			t.Errorf("ParseVersion(%q) 出错: %v", tc.raw, err)
			continue
		}
		if v.Normalized != tc.norm || v.Prerelease != tc.pre || fmt.Sprint(v.Core) != fmt.Sprint(tc.core) {
			t.Errorf("ParseVersion(%q)=%+v，期望主干 %v 预发布 %q 归一 %q", tc.raw, v, tc.core, tc.pre, tc.norm)
		}
	}
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2.0.0", "2.0.0a3", 1},   // 正式版 > 预发布版（与 2.0.0-beta.16 同口径）
		{"2.0.0a3", "2.0.0a2", 1}, // 同族版次按字母标识字典序（沿用 comparePrerelease 语义）
		{"2.0.0a3", "2.0.0b1", -1},
		{"2.0.0a3", "2.0.0rc1", -1},
		{"v2.0.0a3", "2.0.0a3", 0},
		{"2.0.0a3", "1.0.6", 1},
		{"2.1.2", "2.0.0a3", 1},
	} {
		got, err := CompareVersions(tc.a, tc.b)
		if err != nil {
			t.Errorf("CompareVersions(%q,%q) 出错: %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("CompareVersions(%q,%q)=%d，期望 %d", tc.a, tc.b, got, tc.want)
		}
	}
	// 认不出的段仍然报错，不编一个版本出来。
	for _, bad := range []string{"1.0.x", "2.0.0~1", "1.0.0_2", "nightly"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) 不该认账", bad)
		}
	}
}

// 判据 5：VersionsEqual 与 CompareVersions 分工不能混。
func TestVersionsEqualVsCompare(t *testing.T) {
	if !VersionsEqual("v0.14.0", "0.14.0") {
		t.Error("写法归一后应相等")
	}
	if VersionsEqual("1.0", "1.0.0") {
		t.Error("写法不同就不该 Equal（那是 Compare 的活）")
	}
	c, _ := CompareVersions("1.0", "1.0.0")
	if c != 0 {
		t.Error("版本相同 Compare 应返回 0")
	}
}

// 判据 6：唤窗位必须能明说"唤不回来"（红线 A3：不许留假钮）。
func TestWakeCanSayUnavailable(t *testing.T) {
	w := WakeSlot()
	if w.CanWake("whatever") {
		t.Error("默认实现没有唤窗通路，CanWake 应为假")
	}
	err := w.Wake("whatever")
	if !errors.Is(err, ErrWakeUnavailable) {
		t.Errorf("Wake 应报 ErrWakeUnavailable，实际: %v", err)
	}
}

// 判据 7：引擎里不许硬编码软件名（差异只许在 internal/spec）。
func TestNoSoftwareNamesHardcoded(t *testing.T) {
	// 自检：拿 spec 包里登记的差异名去全仓搜
	known := map[string]bool{}
	for _, a := range spec.AllAliases() {
		for _, f := range a.From {
			known[strings.ToLower(f)] = true
		}
	}
	// 另外几个常见软件名（不是别名表里的，但也不该出现在引擎里）
	for _, n := range []string{"airsnip", "flclash", "heukms", "ccswitch", "quickmenu"} {
		known[n] = true
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(string(b))
		// 只看字符串字面量形态（带引号）—— 注释里解释为什么是允许的
		for name := range known {
			for _, q := range []string{`"` + name + `"`, `"` + name + ` `} {
				if strings.Contains(text, q) {
					t.Errorf("%s 里硬编码了软件名 %q（差异只许在 internal/spec）", e.Name(), name)
				}
			}
		}
	}
}

// 判据 9：空的 spec 字段要被拒绝（不许静默放过）。
func TestSpecValidation(t *testing.T) {
	empty := spec.Spec{ID: "x"}
	if err := installSpecOK(empty); err == nil {
		t.Error("缺来源的 spec 不该通过装位校验")
	}
	if err := uninstallSpecOK(empty); err == nil {
		t.Error("缺锚点的 spec 不该通过卸位校验")
	}
	_ = filepath.Join // 保持 import 有用（将来判据会查真实路径）
}
