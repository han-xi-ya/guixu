package engine

import (
	"fmt"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func (h *Host) sourceReleases(s spec.Spec) ([]artifact.Release, bool, error) {
	switch s.Source.Kind {
	case "Github":
		return h.Art.Releases(s.Source.Owner, s.Source.Name)
	case "Site":
		rows, err := h.Art.SiteReleases(s.Source.FeedURL)
		return rows, false, err
	default:
		return nil, false, fmt.Errorf("不支持的发布来源：%q", s.Source.Kind)
	}
}
