package spec

import (
	"strings"
	"testing"
)

func TestRegisterRejectsIncompleteWithoutMutation(t *testing.T) {
	base := GitHubPortable{
		ID: "demo", NameCN: "示例", Owner: "owner", Repo: "repo",
		AssetKind: "zip", AssetPattern: "demo-*.zip", Exe: "demo.exe",
	}.Spec()
	for _, tc := range []struct {
		field string
		clear func(*Spec)
	}{
		{"id", func(s *Spec) { s.ID = " " }},
		{"nameCn", func(s *Spec) { s.NameCN = "" }},
		{"source.kind", func(s *Spec) { s.Source.Kind = "" }},
		{"source.owner", func(s *Spec) { s.Source.Owner = " " }},
		{"source.name", func(s *Spec) { s.Source.Name = "" }},
		{"asset.kind", func(s *Spec) { s.Asset.Kind = "" }},
		{"asset.pattern", func(s *Spec) { s.Asset.Pattern = "" }},
		{"layout.anchor", func(s *Spec) { s.Layout.Anchor = "" }},
		{"process.exe", func(s *Spec) { s.Asset.Kind = "bareExe"; s.Process.Exe = "" }},
		{"source.feedUrl", func(s *Spec) { s.Source = Source{Kind: "Direct"} }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			r := specRegistry{}
			s := base
			tc.clear(&s)
			if err := r.register(s); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("缺少 %s 时返回 %v", tc.field, err)
			}
			if _, ok := r[s.ID]; ok {
				t.Fatal("无效声明已入目录")
			}
		})
	}
}

func TestRegisterDuplicateKeepsOriginal(t *testing.T) {
	r := specRegistry{}
	s := airsnip
	if err := r.register(s); err != nil {
		t.Fatal(err)
	}
	s.NameCN = "重复条目"
	if err := r.register(s); err == nil || !strings.Contains(err.Error(), s.ID) {
		t.Fatalf("重复登记没有报告冲突 ID：%v", err)
	}
	if r[s.ID].NameCN != airsnip.NameCN {
		t.Fatal("重复 ID 覆盖了原始声明")
	}
}

func TestValidateNonPortableDeclarations(t *testing.T) {
	for _, source := range []string{"Site", "Direct"} {
		for _, kind := range []string{"msi", "msix", "rar5", "nsis"} {
			s := Spec{
				ID: "demo", NameCN: "示例", Source: Source{Kind: source, FeedURL: "https://example.org/release"},
				Asset: AssetRule{Kind: kind},
			}
			if err := Validate(s); err != nil {
				t.Errorf("%s/%s 不依赖 GitHub 仓库或便携形态字段：%v", source, kind, err)
			}
		}
	}
}
