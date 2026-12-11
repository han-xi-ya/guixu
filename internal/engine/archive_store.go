package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

var archiveVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,4}$`)

type ArchiveStore struct {
	Root       string
	Source     spec.Spec
	Client     *artifact.Client
	OnDownload Reporter
}

type ArchiveRelease struct {
	Version string
	asset   artifact.Asset
}

// Display 给出界面用的摘要档与体量（后端算好，界面不自己换算）。
func (r ArchiveRelease) Display() (digest, size string) {
	if d, err := artifact.ParseDigest(r.asset.Digest); err == nil && len(d) >= 12 {
		digest = "官方摘要 " + d[:12] + "…"
	}
	if r.asset.Size > 0 {
		size = HumanBytes(r.asset.Size)
	}
	return
}

func (s ArchiveStore) Releases() ([]ArchiveRelease, bool, error) {
	rs, cached, err := s.Client.Releases(s.Source.Source.Owner, s.Source.Source.Name)
	if err != nil {
		return nil, cached, err
	}
	var out []ArchiveRelease
	for _, r := range rs {
		v := strings.TrimPrefix(r.TagName, "v")
		if r.Draft || r.Prerelease || !archiveVersion.MatchString(v) {
			continue
		}
		name := strings.ReplaceAll(s.Source.Asset.Pattern, "{version}", v)
		var selected artifact.Asset
		n := 0
		for _, a := range r.Assets {
			if a.Name == name {
				n++
				selected = a
			}
		}
		if n != 1 || selected.URL == "" {
			continue
		}
		if _, err := artifact.AssetDigest(selected); err != nil {
			continue
		}
		out = append(out, ArchiveRelease{v, selected})
	}
	return out, cached, nil
}

func (s ArchiveStore) dir() string { return filepath.Join(s.Root, "archives", s.Source.ID) }

func (s ArchiveStore) Save(r ArchiveRelease) error {
	if !archiveVersion.MatchString(r.Version) || r.asset.Name != strings.ReplaceAll(s.Source.Asset.Pattern, "{version}", r.Version) {
		return errors.New("无效的归档版本")
	}
	digest, err := artifact.AssetDigest(r.asset)
	if err != nil {
		return err
	}
	dir := s.dir()
	for _, p := range []string{s.Root, filepath.Dir(dir), dir} {
		if err := os.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if err := plainDirs(p); err != nil {
			return err
		}
	}
	dest := filepath.Join(dir, r.Version)
	if _, err := os.Lstat(dest); err == nil {
		return &AlreadyThereError{Path: dest}
	} else if !os.IsNotExist(err) {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".incoming-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if _, err := s.Client.FetchContext(context.Background(), r.asset, digest, filepath.Join(stage, digest+".rar"), s.OnDownload); err != nil {
		return err
	}
	return os.Rename(stage, dest)
}

func (s ArchiveStore) Local() ([]string, error) {
	dir := s.dir()
	if err := plainDirs(dir); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var vs []string
	for _, e := range es {
		if archiveVersion.MatchString(e.Name()) && e.IsDir() {
			vs = append(vs, e.Name())
		}
	}
	return vs, nil
}

func (s ArchiveStore) stored(v string) (string, string, error) {
	if !archiveVersion.MatchString(v) {
		return "", "", errors.New("无效的归档版本")
	}
	dir := filepath.Join(s.dir(), v)
	if err := plainDirs(dir); err != nil {
		return "", "", err
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return "", "", err
	}
	if len(es) != 1 || !strings.HasSuffix(es[0].Name(), ".rar") {
		return "", "", errors.New("本地归档结构有变，未操作")
	}
	name := es[0].Name()
	digest, err := artifact.ParseDigest("sha256:" + strings.TrimSuffix(name, ".rar"))
	if err != nil {
		return "", "", err
	}
	if err := layoutFile(dir, name); err != nil {
		return "", "", err
	}
	return filepath.Join(dir, name), digest, nil
}

func (s ArchiveStore) Verify(v string) error {
	path, digest, err := s.stored(v)
	if err != nil {
		return err
	}
	got, err := artifact.HashFile(path)
	if err != nil {
		return err
	}
	if got != digest {
		return fmt.Errorf("%w：%s", artifact.ErrDigestMismatch, v)
	}
	return nil
}

func (s ArchiveStore) Remove(v string) error {
	path, _, err := s.stored(v)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return os.Remove(filepath.Dir(path))
}
