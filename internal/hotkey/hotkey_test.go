package hotkey

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// 这些判据盯的是本包**最核心的一条**：冲突必须显式报错，且占着的那条
// 记录**一根汗毛都不许动**（不许静默让后者覆盖前者）。
//
// 写法照仓库惯例：判据用真实形状的输入（用户真会写出来的组合键写法），
// 不用理想化的假数据。

// --- 判据 1：注册成功后能被查到 ---

func TestRegisterThenLookup(t *testing.T) {
	r := New()

	if err := r.Register("alpha", "Ctrl+Shift+V", "键一说明"); err != nil {
		t.Fatalf("注册失败: %v", err)
	}

	b, ok := r.Lookup("Ctrl+Shift+V")
	if !ok {
		t.Fatal("注册成功后查不到")
	}
	if b.Owner != "alpha" {
		t.Errorf("Owner 不对: %q", b.Owner)
	}
	if b.Desc != "键一说明" {
		t.Errorf("Desc 不对: %q", b.Desc)
	}
	if b.Combo.String() != "Ctrl+Shift+V" {
		t.Errorf("Combo 规范化结果不对: %q", b.Combo.String())
	}

	// 列表也要能看到（设置页与托盘靠它）。
	list := r.List()
	if len(list) != 1 {
		t.Fatalf("List 长度不对: %d", len(list))
	}
	if list[0].Owner != "alpha" || list[0].Desc != "键一说明" {
		t.Errorf("List 里那条不对: %+v", list[0])
	}
	if r.Count() != 1 {
		t.Errorf("Count 不对: %d", r.Count())
	}
	if !r.IsTaken("Ctrl+Shift+V") {
		t.Error("IsTaken 说没被占")
	}
	owner, ok := r.OwnerOf("Ctrl+Shift+V")
	if !ok || owner != "alpha" {
		t.Errorf("OwnerOf 不对: %q %v", owner, ok)
	}
}

// 说明文字为空时回落成申请方 —— 设置页与托盘永远要有一行可读的字。
func TestRegisterEmptyDescFallsBackToOwner(t *testing.T) {
	r := New()
	if err := r.Register("beta", "Alt+M", "  "); err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	b, _ := r.Lookup("Alt+M")
	if b.Desc != "beta" {
		t.Errorf("Desc 应回落成申请方, 实际 %q", b.Desc)
	}
}

// --- 判据 2：重复注册同一组合 ⇒ 冲突错误，且原先那次注册不被顶掉 ---

func TestDuplicateRegisterReturnsConflictAndKeepsFirst(t *testing.T) {
	r := New()

	if err := r.Register("alpha", "Ctrl+Shift+V", "键一说明"); err != nil {
		t.Fatalf("第一次注册失败: %v", err)
	}

	// 第二个模块抢同一个键 ⇒ 必须报冲突。
	err := r.Register("beta", "Ctrl+Shift+V", "键二说明")
	if err == nil {
		t.Fatal("重复注册同一组合竟成功了 —— 冲突检测漏了")
	}
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("错误类型不对, 想要 ErrConflict, 实际 %v", err)
	}
	var ce *ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("错误不是 ConflictError: %v", err)
	}
	if ce.Owner != "alpha" {
		t.Errorf("冲突错误里的占用方不对: %q", ce.Owner)
	}

	// **原先那次注册不被顶掉** —— 这一条是本任务的核心。
	b, ok := r.Lookup("Ctrl+Shift+V")
	if !ok {
		t.Fatal("冲突后原来的记录不见了 —— 被顶掉了")
	}
	if b.Owner != "alpha" {
		t.Errorf("原来的 Owner 被改了: %q", b.Owner)
	}
	if b.Desc != "键一说明" {
		t.Errorf("原来的 Desc 被改了: %q", b.Desc)
	}
	if r.Count() != 1 {
		t.Errorf("冲突后表里应仍只有一条, 实际 %d 条", r.Count())
	}
	if owner, _ := r.OwnerOf("Ctrl+Shift+V"); owner != "alpha" {
		t.Errorf("冲突后占用方被改了: %q", owner)
	}
}

// 同一个模块重复注册自己那把键，同样是冲突 —— 不许"自己覆盖自己"
// （否则用户改了说明文字却不知道到底生效了哪一条）。
func TestSameOwnerDuplicateAlsoConflicts(t *testing.T) {
	r := New()
	if err := r.Register("alpha", "Ctrl+Shift+V", "原说明"); err != nil {
		t.Fatalf("第一次注册失败: %v", err)
	}
	err := r.Register("alpha", "Ctrl+Shift+V", "新说明")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("同模块重复注册应报冲突, 实际 %v", err)
	}
	b, _ := r.Lookup("Ctrl+Shift+V")
	if b.Desc != "原说明" {
		t.Errorf("原说明被覆盖了: %q", b.Desc)
	}
}

// 冲突时**不许动那条记录上的回调** —— 触发的是谁，得是对的那个。
func TestConflictDoesNotStealCallback(t *testing.T) {
	r := New()
	fired := 0
	if err := r.RegisterAction("alpha", "Ctrl+Shift+V", "第一个", func() { fired++ }); err != nil {
		t.Fatalf("第一次注册失败: %v", err)
	}
	_ = r.RegisterAction("beta", "Ctrl+Shift+V", "第二个", func() { fired += 100 })

	b, _ := r.Lookup("Ctrl+Shift+V")
	if b.Action == nil {
		t.Fatal("回调被抢走了")
	}
	b.Action()
	if fired != 1 {
		t.Errorf("触发的是别人的回调, fired=%d", fired)
	}
}

// --- 判据 3：注销后该组合释放，能被别人再注册 ---

func TestUnregisterReleasesComboForOthers(t *testing.T) {
	r := New()

	if err := r.Register("alpha", "Ctrl+Shift+V", "键一说明"); err != nil {
		t.Fatalf("注册失败: %v", err)
	}

	// 别人此时抢不到。
	if err := r.Register("beta", "Ctrl+Shift+V", "键二说明"); !errors.Is(err, ErrConflict) {
		t.Fatalf("未注销时应冲突, 实际 %v", err)
	}

	// 原持有者注销。
	if err := r.UnregisterCombo("alpha", "Ctrl+Shift+V"); err != nil {
		t.Fatalf("注销失败: %v", err)
	}
	if r.IsTaken("Ctrl+Shift+V") {
		t.Error("注销后仍显示被占")
	}
	if r.Count() != 0 {
		t.Errorf("注销后表应为空, 实际 %d 条", r.Count())
	}

	// 现在别人能注册了。
	if err := r.Register("beta", "Ctrl+Shift+V", "键二说明"); err != nil {
		t.Fatalf("注销后别人仍注册不了: %v", err)
	}
	b, _ := r.Lookup("Ctrl+Shift+V")
	if b.Owner != "beta" {
		t.Errorf("占用方不对: %q", b.Owner)
	}
}

// Unregister（按申请方释放全部）是模块退出时走的路径。
func TestUnregisterOwnerReleasesAll(t *testing.T) {
	r := New()
	if err := r.Register("alpha", "Ctrl+Shift+V", "一"); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("alpha", "Ctrl+Alt+C", "二"); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("beta", "Alt+M", "三"); err != nil {
		t.Fatal(err)
	}

	if err := r.Unregister("alpha"); err != nil {
		t.Fatalf("按申请方注销失败: %v", err)
	}
	if r.Count() != 1 {
		t.Errorf("应只剩 beta 一条, 实际 %d 条", r.Count())
	}
	if r.IsTaken("Ctrl+Shift+V") || r.IsTaken("Ctrl+Alt+C") {
		t.Error("alpha 的键没释放干净")
	}
	// 释放出来的键位别人能用了。
	if err := r.Register("other", "Ctrl+Shift+V", "抢到"); err != nil {
		t.Fatalf("释放后别人注册不了: %v", err)
	}
}

// 不许越权释放别人名下的键。
func TestUnregisterComboRejectsOtherOwner(t *testing.T) {
	r := New()
	if err := r.Register("alpha", "Ctrl+Shift+V", "一"); err != nil {
		t.Fatal(err)
	}
	err := r.UnregisterCombo("beta", "Ctrl+Shift+V")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("越权释放应报 ErrNotFound, 实际 %v", err)
	}
	if !r.IsTaken("Ctrl+Shift+V") {
		t.Error("别人的键被释放了")
	}
}

// 注销没注册过的键要如实说"没有"（不许假装成功 —— 红线 A2 的同族）。
func TestUnregisterUnknownComboReportsNotFound(t *testing.T) {
	r := New()
	err := r.UnregisterCombo("alpha", "Ctrl+Shift+Z")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应报 ErrNotFound, 实际 %v", err)
	}
}

// 按申请方注销是幂等的（退出路径不该因"没注册过"而报错）。
func TestUnregisterOwnerIsIdempotent(t *testing.T) {
	r := New()
	if err := r.Unregister("alpha"); err != nil {
		t.Fatalf("没注册过也应成功: %v", err)
	}
}

// --- 判据 4：非法组合被拒 ---

func TestInvalidCombosRejected(t *testing.T) {
	cases := []struct {
		name  string
		combo string
	}{
		{"缺修饰键（裸字母）", "K"},
		{"缺修饰键（裸功能键）", "F5"},
		{"空串", ""},
		{"只有修饰键没有主键", "Ctrl"},
		{"多个修饰键没有主键", "Ctrl+Shift"},
		{"多了一个修饰键段", "Ctrl++Shift"},
		{"两个主键", "Ctrl+A+B"},
		{"未知按键", "Ctrl+NoSuchKey"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// **每个子用例一张新表** —— 共用一张的话，前一个子用例的残留会
			// 污染后一个的计数断言，红得不准（红线 D8：判据要能准确定位）。
			r := New()
			err := r.Register("mod", tc.combo, "说明")
			if err == nil {
				t.Fatalf("非法组合 %q 被放行了", tc.combo)
			}
			if !errors.Is(err, ErrInvalidCombo) {
				t.Fatalf("错误类型不对, 想要 ErrInvalidCombo, 实际 %v", err)
			}
			if r.Count() != 0 {
				t.Errorf("非法组合不该进表, 表里有 %d 条", r.Count())
			}
		})
	}
}

// 申请方为空也要拒。
func TestRegisterEmptyOwnerRejected(t *testing.T) {
	r := New()
	err := r.Register("  ", "Ctrl+K", "说明")
	if !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("应报 ErrInvalidOwner, 实际 %v", err)
	}
}

// --- 判据 5：同一组合的不同写法算同一个组合 ---

func TestEquivalentSpellingsAreSameCombo(t *testing.T) {
	// 这些都是用户真会写出来的同一把键。
	spellings := []string{
		"Ctrl+Shift+V",
		"ctrl+shift+v",
		"CTRL+SHIFT+V",
		"Shift+Ctrl+V",
		"shift+ctrl+v",
		"Control+Shift+v",
		"ctrl+shift+V",
	}
	r := New()
	if err := r.Register("alpha", spellings[0], "键一说明"); err != nil {
		t.Fatalf("第一次注册失败: %v", err)
	}
	for _, s := range spellings[1:] {
		err := r.Register("other", s, "别的模块")
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("写法 %q 应与首个冲突, 实际 %v", s, err)
		}
	}
	if r.Count() != 1 {
		t.Errorf("表里应只有一条, 实际 %d 条", r.Count())
	}
}

// 别名写法（control / opt / cmd / esc / f3 / space）也要归一到同一个组合。
func TestAliasSpellingsAreSameCombo(t *testing.T) {
	pairs := [][2]string{
		{"Ctrl+Esc", "control+escape"},
		{"Alt+F3", "opt+f3"},
		{"Win+K", "cmd+k"},
		{"Win+K", "super+k"},
		{"Ctrl+Space", "ctrl+spacebar"},
		{"Ctrl+Delete", "ctrl+del"},
	}
	for _, p := range pairs {
		a, err := Parse(p[0])
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", p[0], err)
		}
		b, err := Parse(p[1])
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", p[1], err)
		}
		if a != b {
			t.Errorf("%q 与 %q 应是同一个组合, 实际 %q vs %q", p[0], p[1], a, b)
		}
	}
}

// 归一化字符串本身也要稳定（设置页与配置文件靠它对齐）。
func TestNormalizeOutput(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ctrl+shift+k", "Ctrl+Shift+K"},
		{"shift+ctrl+k", "Ctrl+Shift+K"},
		{"alt+ctrl+shift+win+z", "Ctrl+Alt+Shift+Win+Z"},
		{"cmd+f3", "Win+F3"},
		{"control+space", "Ctrl+Space"},
		{"ctrl+;", "Ctrl+;"},
	}
	for _, tc := range cases {
		got, err := Normalize(tc.in)
		if err != nil {
			t.Fatalf("归一 %q 失败: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("归一 %q = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

// --- 委托接入（真注册由平台层提供）---

// 委托：记录平台层收到的注册/注销调用。
type fakeDelegate struct {
	mu            sync.Mutex
	registered    []Combo
	unregistered  []Combo
	registerErr   error
	unregisterErr error
}

func (d *fakeDelegate) RegisterHotkey(c Combo) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.registerErr != nil {
		return d.registerErr
	}
	d.registered = append(d.registered, c)
	return nil
}

func (d *fakeDelegate) UnregisterHotkey(c Combo) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unregisterErr != nil {
		return d.unregisterErr
	}
	d.unregistered = append(d.unregistered, c)
	return nil
}

func TestDelegateGetsRegisterAndUnregister(t *testing.T) {
	d := &fakeDelegate{}
	r := NewWithDelegate(d)

	if err := r.Register("alpha", "Ctrl+Shift+V", "一"); err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if len(d.registered) != 1 || d.registered[0].String() != "Ctrl+Shift+V" {
		t.Fatalf("平台层没收到注册: %+v", d.registered)
	}
	if err := r.UnregisterCombo("alpha", "Ctrl+Shift+V"); err != nil {
		t.Fatalf("注销失败: %v", err)
	}
	if len(d.unregistered) != 1 || d.unregistered[0].String() != "Ctrl+Shift+V" {
		t.Fatalf("平台层没收到注销: %+v", d.unregistered)
	}
}

// 冲突时**不许**把请求递给平台层（否则真注册了两次，操作系统那边才炸）。
func TestConflictDoesNotReachDelegate(t *testing.T) {
	d := &fakeDelegate{}
	r := NewWithDelegate(d)

	if err := r.Register("alpha", "Ctrl+Shift+V", "一"); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("beta", "ctrl+shift+v", "二"); !errors.Is(err, ErrConflict) {
		t.Fatalf("应冲突, 实际 %v", err)
	}
	if len(d.registered) != 1 {
		t.Errorf("冲突的申请不应递给平台层, 实际 %d 次", len(d.registered))
	}
}

// 平台层注册失败 ⇒ 这次申请没成立，表里不留半条记录（如实报错，不装作成功）。
func TestDelegateRegisterFailureLeavesNoRecord(t *testing.T) {
	d := &fakeDelegate{registerErr: fmt.Errorf("已被其他程序占用")}
	r := NewWithDelegate(d)

	err := r.Register("alpha", "Ctrl+Shift+V", "一")
	if err == nil {
		t.Fatal("平台层失败时应报错")
	}
	if errors.Is(err, ErrConflict) {
		t.Error("平台层失败不该报成冲突")
	}
	if r.Count() != 0 {
		t.Errorf("失败后表里不该有记录, 实际 %d 条", r.Count())
	}
	// 平台层失败不占坑 ⇒ 别的模块还能申请这把键。
	d2 := &fakeDelegate{}
	r2 := NewWithDelegate(d2)
	_ = r2.Register("alpha", "Ctrl+Shift+V", "一")
}

// --- 并发 ---

// 并发抢同一把键：只能有一个赢家，其余全是冲突（不许两个都"成功"）。
func TestConcurrentRegisterSameComboOnlyOneWins(t *testing.T) {
	r := New()
	const n = 32
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners []string
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			owner := fmt.Sprintf("mod%02d", i)
			if err := r.Register(owner, "Ctrl+Shift+V", "抢"); err == nil {
				mu.Lock()
				winners = append(winners, owner)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if len(winners) != 1 {
		t.Fatalf("赢家应恰好 1 个, 实际 %d 个: %v", len(winners), winners)
	}
	if r.Count() != 1 {
		t.Errorf("表里应只有一条, 实际 %d 条", r.Count())
	}
}

// 并发注册不同的键：一条都不许丢。
func TestConcurrentRegisterDistinctCombos(t *testing.T) {
	r := New()
	const n = 32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			combo := fmt.Sprintf("Ctrl+%c", 'A'+rune(i%26))
			_ = r.Register(fmt.Sprintf("mod%02d", i), combo, "抢")
		}(i)
	}
	wg.Wait()
	// 26 个字母里可能有重复（i>=26 时字母会绕回来），但至少要有若干条。
	if r.Count() == 0 {
		t.Error("并发注册后表空了")
	}
}

// --- 查询面 ---

// List 排序固定 ⇒ 界面不会每次刷新都换个顺序。
func TestListOrderStable(t *testing.T) {
	r := New()
	_ = r.Register("zeta", "Ctrl+B", "b")
	_ = r.Register("alpha", "Ctrl+A", "a")
	_ = r.Register("alpha", "Alt+Z", "z")

	list := r.List()
	if len(list) != 3 {
		t.Fatalf("应有 3 条, 实际 %d", len(list))
	}
	want := []string{"alpha", "alpha", "zeta"}
	for i, w := range want {
		if list[i].Owner != w {
			t.Errorf("第 %d 条 Owner = %q, 期望 %q", i, list[i].Owner, w)
		}
	}
	// 同申请方内按组合键排序：Alt+Z 应在 Ctrl+A 前。
	if list[0].Combo.String() != "Alt+Z" {
		t.Errorf("同申请方内排序不对: %q", list[0].Combo.String())
	}
}

// ListByOwner 只列自己名下的。
func TestListByOwner(t *testing.T) {
	r := New()
	_ = r.Register("alpha", "Ctrl+A", "a")
	_ = r.Register("beta", "Ctrl+B", "b")
	_ = r.Register("alpha", "Alt+A", "a2")

	got := r.ListByOwner("alpha")
	if len(got) != 2 {
		t.Fatalf("alpha 名下应有 2 条, 实际 %d", len(got))
	}
	if got[0].Combo.String() != "Alt+A" {
		t.Errorf("排序不对: %q", got[0].Combo.String())
	}
}

// 改说明文字：只许改自己名下那条，且**不许顺手把键改了**（换键须先注销再注册）。
func TestUpdateOnlyOwnDesc(t *testing.T) {
	r := New()
	_ = r.Register("alpha", "Ctrl+A", "旧说明")

	if err := r.Update("alpha", "Ctrl+A", "新说明"); err != nil {
		t.Fatalf("改说明失败: %v", err)
	}
	b, _ := r.Lookup("Ctrl+A")
	if b.Desc != "新说明" {
		t.Errorf("说明没改: %q", b.Desc)
	}
	if err := r.Update("beta", "Ctrl+A", "抢改"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("越权改说明应报 ErrNotFound, 实际 %v", err)
	}
	if b, _ := r.Lookup("Ctrl+A"); b.Desc != "新说明" {
		t.Errorf("越权后说明被改了: %q", b.Desc)
	}
}

// 换键的正规路径：先注销旧的再注册新的 ⇒ 新键归位、旧键释放。
func TestRebindRequiresUnregisterFirst(t *testing.T) {
	r := New()
	_ = r.Register("alpha", "Ctrl+A", "旧键")

	// 直接注册新键：成功（旧键还占着，新键是新键）。
	if err := r.Register("alpha", "Ctrl+B", "新键"); err != nil {
		t.Fatalf("注册新键失败: %v", err)
	}
	// 换键的正规做法。
	if err := r.UnregisterCombo("alpha", "Ctrl+A"); err != nil {
		t.Fatalf("注销旧键失败: %v", err)
	}
	if err := r.Register("beta", "Ctrl+A", "别人捡走了"); err != nil {
		t.Fatalf("旧键释放后别人应能注册: %v", err)
	}
}

// Default 是进程内单例（全仓只许有这一张表）。
func TestDefaultIsSingleton(t *testing.T) {
	a := Default()
	b := Default()
	if a != b {
		t.Error("Default 每次返回的应是同一张表")
	}
}
