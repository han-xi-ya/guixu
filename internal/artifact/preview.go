package artifact

import (
	"errors"
	"fmt"
)

// PreviewReleases deliberately does not populate the official release cache.
func (c *Client) PreviewReleases(owner, repo string) ([]Release, string, error) {
	var failures []error
	for _, base := range c.PreviewBases {
		// 镜像预览永远匿名、不带条件请求头（token/ETag 只走官方 API，红线）。
		rows, _, _, err := c.releasePage(base, owner, repo, "", false)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", base, err))
			continue
		}
		for i := range rows {
			for j := range rows[i].Assets {
				a := &rows[i].Assets[j]
				a.Digest = ""
				a.URL = ""
			}
		}
		return rows, base, nil
	}
	return nil, "", errors.Join(failures...)
}
