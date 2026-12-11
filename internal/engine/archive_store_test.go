package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func TestArchiveStoreVerifiedRAR(t *testing.T) {
	// 归档制自 2026-12-11 起没有在册软件（heukms 已迁完整托管）；这里用本地夹具
	// 保住"只存带官方摘要的原包"这条机制的回归。
	source := spec.Spec{
		ID:     "archivefixture",
		Source: spec.Source{Kind: "Github", Owner: "zbezj", Name: "HEU_KMS_Activator"},
		Asset:  spec.AssetRule{Kind: "rar", Pattern: "HEU_KMS_Activator_v{version}.rar"},
	}
	const name = "HEU_KMS_Activator_v65.0.1.rar"
	payload := []byte("opaque archive fixture")
	valid := fakeAsset{Name: name, Body: payload, Digest: digestOf(payload)}
	s := ArchiveStore{Root: t.TempDir(), Source: source, Client: newUpstream(t, []fakeRelease{
		{Tag: "65.0.1", Assets: []fakeAsset{{Name: "HEU_KMS_Activator_v65.0.1.iso", Body: payload, Digest: digestOf(payload)}, valid}},
		{Tag: "65.0.0", Assets: []fakeAsset{{Name: "HEU_KMS_Activator_v65.0.0.rar", NoDigest: true}}},
	})}
	rs, _, err := s.Releases()
	if err != nil || len(rs) != 1 || rs[0].asset.Name != name {
		t.Fatalf("releases: %v, %v", rs, err)
	}
	bad := rs[0]
	bad.asset.Digest = digestOf([]byte("different bytes"))
	if err := s.Save(bad); !errors.Is(err, artifact.ErrDigestMismatch) {
		t.Fatalf("wrong digest: %v", err)
	}
	if versions, err := s.Local(); err != nil || len(versions) != 0 {
		t.Fatalf("published failed archive: %v, %v", versions, err)
	}
	r := rs[0]
	var received, size int64
	s.OnDownload = func(n, total int64) { received, size = n, total }
	if err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	if received != int64(len(payload)) || received != size {
		t.Fatalf("archive bytes = %d/%d", received, size)
	}
	if err := s.Verify(r.Version); err != nil {
		t.Fatal(err)
	}
	path, _, err := s.stored(r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(r.Version); !errors.Is(err, artifact.ErrDigestMismatch) {
		t.Fatalf("changed archive: %v", err)
	}
	if err := s.Save(r); err == nil {
		t.Fatal("overwrote existing version")
	}
	foreign := filepath.Join(filepath.Dir(path), "owner.txt")
	if err := os.WriteFile(foreign, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(r.Version); err == nil {
		t.Fatal("removed a directory with unrelated files")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(r.Version); err != nil {
		t.Fatal(err)
	}
	if versions, err := s.Local(); err != nil || len(versions) != 0 {
		t.Fatalf("local after removal: %v, %v", versions, err)
	}
}
