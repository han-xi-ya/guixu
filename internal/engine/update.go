package engine

import (
	"errors"
	"fmt"
	"strings"

	"guixu/internal/spec"
	"guixu/internal/unpack"
)

// UpdateSource 是**「更新」位**的意图型接口。
//
// 判定归引擎，取数走 internal/artifact（归墟自己的通道，不借旧实现）。
type UpdateSource interface {
	// Check 检查某一家有没有新版本。
	Check(id string, current string) (UpdateResult, error)
}

// UpdateKind 是更新检查的**三种互斥结果**。
//
// # 为什么这三种必须分开（旧实现D 族反复强调）
//
// 混在一起的典型症状：把"查不到"显示成"官方没有新版" ——
// 那是**谎**，不是简化（红线 A1：不许为了少写代码而改写拒绝原因）。
// 另一种：把"这一家不支持更新"显示成"已是最新"，同样是假话。
type UpdateKind uint8

const (
	// UpdateUnsupported 表示**这一家结构上不支持更新检查**（不是失败）。
	UpdateUnsupported UpdateKind = iota + 1
	// UpdateNone 表示**确实查过了，没有新版**。
	UpdateNone
	// UpdateAvailable 表示查到新版。
	UpdateAvailable
	// UpdateFailed 表示**取数失败** —— 不许折成 UpdateNone（红线 A2）。
	UpdateFailed
)

// String 给机主看的人话。
func (k UpdateKind) String() string {
	switch k {
	case UpdateUnsupported:
		return "不支持更新检查"
	case UpdateNone:
		return "已是最新"
	case UpdateAvailable:
		return "有新版"
	case UpdateFailed:
		return "检查失败"
	default:
		return "未知状态"
	}
}

// UpdateResult 是一次检查的结果。
type UpdateResult struct {
	// Kind 是四种之一，不许为零值（零值 = 没检查，不是任何结论）。
	Kind UpdateKind
	// Version 是查到的目标版本；只有 Kind=UpdateAvailable 时才非空。
	Version string
	// Reason 是失败或不支持时的说明（红线 A1：说清是真拒绝，不是改写）。
	Reason string
}

// NewUnsupported 造一条"不支持更新"的结果。
func NewUnsupported(why string) UpdateResult {
	return UpdateResult{Kind: UpdateUnsupported, Reason: why}
}

// NewNoUpdate 造一条"查过，没有新版"的结果。
func NewNoUpdate() UpdateResult {
	return UpdateResult{Kind: UpdateNone}
}

// NewUpdateAvailable 造一条"有新版"的结果。
func NewUpdateAvailable(version string) (UpdateResult, error) {
	if version == "" {
		return UpdateResult{}, fmt.Errorf("有新版却没有目标版本号 —— 这是半条结果")
	}
	return UpdateResult{Kind: UpdateAvailable, Version: version}, nil
}

// NewUpdateFailed 造一条"取数失败"的结果。
//
// **不许把失败折成"没有新版"**（红线 A2）：空列表会被上层演成
// "官方没有更新版"，那是把不知道包装成知道。
func NewUpdateFailed(why string) UpdateResult {
	return UpdateResult{Kind: UpdateFailed, Reason: why}
}

// Updater 是「更新」位的实现：**用归墟自己的取数通道查上游**。
//
// 与"查不到就当没新版"相反（红线 A2），本实现把三种结论严格分开：
//
//	上游没登记 / 渠道或包形态不支持 → NewUnsupported（结构性不支持，不是失败）
//	网络断、API 错、无候选        → NewUpdateFailed（取数失败，带原因）
//	查过、没有更高版本            → NewNoUpdate
//	查到更高版本                  → NewUpdateAvailable
type Updater struct {
	H *Host
}

// Check 比对当前生效版与上游可装版。
func (u Updater) Check(id string, current string) (UpdateResult, error) {
	s, ok := spec.Get(id)
	if !ok {
		return NewUnsupported(id + " 没有登记 spec，无从知道上游在哪"), nil
	}
	return u.checkSpec(s, current)
}

func (u Updater) checkSpec(s spec.Spec, current string) (UpdateResult, error) {
	if u.H == nil || u.H.Art == nil {
		return NewUpdateFailed("取数通道没配（Host.Art 为空）"), nil
	}
	if s.Source.Kind != "Github" && s.Source.Kind != "Site" {
		return NewUnsupported("更新检查不支持此发布来源：" + s.Source.Kind), nil
	}
	cs, err := u.H.candidates(s, "")
	if err != nil {
		if errors.Is(err, unpack.ErrUnsupportedKind) {
			return NewUnsupported(err.Error()), nil
		}
		return NewUpdateFailed(err.Error()), nil
	}
	return compareUpdate(cs.list[0].Version, current, cs.fromCache)
}

func compareUpdate(latest, current string, fromCache bool) (UpdateResult, error) {
	const stale = "清单来自旧缓存（上游此刻连不上），结论可能滞后"
	if strings.TrimSpace(current) == "" {
		// 没有"当前版"就无从说"有没有新版"—— 这是一条真状态（已接管但没认定生效），
		// 不是失败也不是"已是最新"。
		reason := "本机还没有生效版本，上游最新是这一版"
		if fromCache {
			reason = "本机还没有生效版本，无法比较；" + stale
		}
		return UpdateResult{Kind: UpdateAvailable, Version: NormalizeVersion(latest), Reason: reason}, nil
	}
	cmp, cerr := CompareVersions(latest, current)
	if cerr != nil {
		// 比不了就把**两边都报出来**：只点"当前版本号"的名，遇到上游写法怪
		// （实测 keyviz 发的是 v2.0.0a3 这种主干直接缀字母版次的标签）就是冤枉本机。
		return NewUpdateFailed("上游版 " + latest + " 与本机版 " + current + " 比不了：" + cerr.Error()), nil
	}
	r := NewNoUpdate()
	if cmp > 0 {
		var err error
		r, err = NewUpdateAvailable(NormalizeVersion(latest))
		if err != nil {
			return r, err
		}
	}
	if fromCache {
		r.Reason = stale
	}
	return r, nil
}

// UpdateSlot 返回更新位的实现。
func UpdateSlot() UpdateSource { return Updater{H: DefaultHost()} }
