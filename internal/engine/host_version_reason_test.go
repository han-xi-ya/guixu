package engine

import (
	"errors"
	"strings"
	"testing"

	"guixu/internal/artifact"
)

func TestHostRequestedVersionRejection(t *testing.T) {
	s := airsnipSpec(t)
	const tag = "v2.0.0"
	const name = "airsnip-2.0.0-win-x64.zip"
	good := fakeAsset{Name: name, Digest: digestOf(nil)}
	older := oneRelease("v1.0.0", "airsnip-1.0.0-win-x64.zip", nil)[0]

	for _, tc := range []struct {
		name   string
		rel    fakeRelease
		reason string
		digest bool
	}{
		{"draft", fakeRelease{Tag: tag, Draft: true, Assets: []fakeAsset{good}}, "草稿", false},
		{"no-match", fakeRelease{Tag: tag}, s.Asset.Pattern, false},
		{"ambiguous", fakeRelease{Tag: tag, Assets: []fakeAsset{good, {Name: "airsnip-debug-win-x64.zip"}}}, "多个资产", false},
		{"missing-digest", fakeRelease{Tag: tag, Assets: []fakeAsset{{Name: name, NoDigest: true}}}, "官方摘要", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := testHost(t, newUpstream(t, []fakeRelease{tc.rel, older}))
			_, err := h.Plan(s, "2.0.0")
			if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), tag) {
				t.Fatalf("Plan: want %q and %q in rejection, got %v", tag, tc.reason, err)
			}
			if tc.digest && !errors.Is(err, artifact.ErrNoDigest) {
				t.Errorf("Plan lost ErrNoDigest: %v", err)
			}
			if v, _, err := h.Latest(s); err != nil || v != "1.0.0" {
				t.Errorf("Latest: got %q, %v; want older installable release", v, err)
			}
		})
	}

	// 预发布版不在拒因之列：资产与官方摘要齐备就能点名装它。
	// "最新"依然是那档正式版 —— 正式版优先由 rankCandidates 排序负责。
	t.Run("prerelease-is-installable", func(t *testing.T) {
		h := testHost(t, newUpstream(t, []fakeRelease{{Tag: tag, Pre: true, Assets: []fakeAsset{good}}, older}))
		p, err := h.Plan(s, "2.0.0")
		if err != nil {
			t.Fatalf("点名装预发布版被拒：%v", err)
		}
		if p.Asset != name {
			t.Errorf("装的是 %q，期望 %q", p.Asset, name)
		}
		if v, _, err := h.Latest(s); err != nil || v != "1.0.0" {
			t.Errorf("Latest=%q, %v；期望正式版 1.0.0 仍压过高位的预发布", v, err)
		}
	})
}
