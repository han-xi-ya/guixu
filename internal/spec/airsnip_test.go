package spec

import "testing"

// 第一份 spec 的判据：把**实测事实**钉住，防止后来人凭印象改数据。
//
// 为什么值得单写：这些数据不是"填着好看"——
// 摘要口径写松一条，就会丢掉 旧实现实证的安全线；
// 自更新怪癖写漏一条，磁盘上的 exe 就会被上游悄悄换掉而账本不知道（红线 B5）。

// TestAirsnipSpecRegistered 钉住"这家已经做了"这件事本身。
func TestAirsnipSpecRegistered(t *testing.T) {
	s, ok := Get("airsnip")
	if !ok {
		t.Fatal("airsnip 的 spec 没有登记到目录单源")
	}
	c := CatalogFor("airsnip")
	if len(c) != 1 {
		t.Fatalf("目录条目数=%d，期望 1", len(c))
	}
	if c[0].NameCN != s.NameCN || c[0].Category != s.Category {
		t.Error("目录条目与 spec 本体不同步 —— registry 单源被破坏")
	}
	// 旧实现的显示名要能被搜到（两家名字不同，不能只留一个）
	found := false
	for _, a := range s.Aliases {
		if a == "AirSnip 截图" {
			found = true
		}
	}
	if !found {
		t.Error("旧实现侧的显示名没进搜索别名 —— 那家的数据就丢了")
	}
}

// TestAirsnipSpecFacts 钉住六面里每一条**会改变引擎行为**的事实。
func TestAirsnipSpecFacts(t *testing.T) {
	s, ok := Get("airsnip")
	if !ok {
		t.Fatal("airsnip 未登记")
	}

	// 来源与资产：两家独立给出同一个 GitHub 地址；后缀闸只认 zip
	if s.Source.Kind != "Github" || s.Source.Owner != "bd-dxg" || s.Source.Name != "airsnip" {
		t.Errorf("来源不对：%+v", s.Source)
	}
	if s.Asset.Pattern != "airsnip-*-win-x64.zip" || s.Asset.Kind != "zip" {
		t.Errorf("资产规则不对：%+v", s.Asset)
	}

	// 落位：版本目录有前缀，锚点是 airsnip.exe，允许单层包装
	if s.Layout.TreePrefix != "airsnip" || s.Layout.Anchor != "airsnip.exe" {
		t.Errorf("落位不对：%+v", s.Layout)
	}
	if s.Layout.AnchorAtRoot {
		t.Error("AnchorAtRoot 应为 false —— 旧实现manager.go:382 明确允许单层包装目录")
	}

	// 进程：无主窗 + WM_COMMAND 信使 + 隐藏消息窗类名；配置不在 exe 目录
	if s.Process.Exe != "airsnip.exe" || s.Process.WindowClass != "airsnip.hidden" {
		t.Errorf("进程规则不对：%+v", s.Process)
	}
	if s.Process.Messenger != "wmCommand" {
		t.Errorf("信使应为 wmCommand，实际 %q", s.Process.Messenger)
	}
	if s.Process.DataRelocate == "" {
		t.Error("缺配置文件位置 —— 引擎就不知道去哪儿压 auto_check_update")
	}
	// 单实例靠进程名快照，没有验过的互斥名不许填
	if s.Process.Mutex != "" {
		t.Errorf("Mutex 应留空（OpenMutex 无实证），实际 %q", s.Process.Mutex)
	}

	// 更新：两处分歧取严 —— 旧实现实证四层校验，不读旧实现的"默认档"为不校验
	if !s.Update.RequireOfficialDigest {
		t.Error("RequireOfficialDigest 必须为 true —— 丢掉 旧实现实证的安全线")
	}

	// 怪癖：四条都有实证，少一条引擎就会在真机上做错动作
	q := s.Quirks
	if !q.Elevate {
		t.Error("Elevate 漏了 —— 未提权拉起会直接得 740")
	}
	if !q.SingleInstanceGlobal {
		t.Error("SingleInstanceGlobal 漏了 —— 第二实例会交接自灭")
	}
	if !q.SelfUpdateConflicts {
		t.Error("SelfUpdateConflicts 漏了 —— 上游会原地覆盖托管 exe（红线 B5）")
	}
	if !q.ExternalInstances {
		t.Error("ExternalInstances 漏了 —— 外部实例可能被误杀（红线 A4）")
	}
	if q.MSIX {
		t.Error("不是 MSIX 渠道形态，是便携 zip")
	}
}

// TestEverySpecHasCompleteSixFaces 是**通用**判据：加第二家时自动生效。
// 六面任何一面留空就红 —— 防止"登记了一半"的 spec 被当成完成品。
func TestEverySpecHasCompleteSixFaces(t *testing.T) {
	for _, s := range All() {
		if s.ID == "" || s.NameCN == "" || s.Category == "" {
			t.Errorf("%s: 身份面不完整", s.ID)
		}
		if s.Source.Kind == "" {
			t.Errorf("%s: 来源面不完整", s.ID)
		}
		if s.Asset.Pattern == "" || s.Asset.Kind == "" {
			t.Errorf("%s: 资产面不完整", s.ID)
		}
		if s.Layout.Anchor == "" {
			t.Errorf("%s: 落位面不完整", s.ID)
		}
		if s.Process.Exe == "" {
			t.Errorf("%s: 进程面不完整", s.ID)
		}
		if len(s.Update.Channels) == 0 {
			t.Errorf("%s: 更新面不完整", s.ID)
		}
	}
}
