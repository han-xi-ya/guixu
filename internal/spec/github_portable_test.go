package spec

import (
	"reflect"
	"testing"
)

func TestGitHubPortableSpec(t *testing.T) {
	for _, tc := range []struct {
		kind, pattern string
		required      []string
		root          bool
	}{
		{"zip", "desktop-*-x64.zip", []string{"assets/ui.dat"}, true},
		{"bareExe", "desktop-*-portable.exe", nil, false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			got := (GitHubPortable{
				ID: "local-id", NameCN: "桌面工具", Description: "测试用", Category: "desktop",
				Aliases: []string{"别名"}, Hidden: true, Owner: "publisher", Repo: "upstream",
				AssetPattern: tc.pattern, AssetKind: tc.kind, Exe: "client.exe",
				Required: tc.required, AnchorAtRoot: tc.root,
			}).Spec()
			want := Spec{
				ID: "local-id", NameCN: "桌面工具", Description: "测试用", Category: "desktop",
				Aliases: []string{"别名"}, Hidden: true,
				Source:  Source{Kind: "Github", Owner: "publisher", Name: "upstream"},
				Asset:   AssetRule{Kind: tc.kind, Pattern: tc.pattern},
				Layout:  Layout{TreePrefix: "local-id", Anchor: "client.exe", Required: tc.required, AnchorAtRoot: tc.root},
				Process: ProcessRule{Exe: "client.exe"},
				Update:  UpdateRule{Channels: []string{"stable"}, RequireOfficialDigest: true},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("声明展开不符：\n得到 %#v\n想要 %#v", got, want)
			}
			if _, ok := Get(got.ID); ok {
				t.Error("展开未登记的声明不应改变默认目录")
			}
		})
	}
}
