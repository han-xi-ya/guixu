package engine

import (
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/spec"
)

func TestHostedPatternTiers(t *testing.T) {
	const primary = "tool-x64-v1.zip"
	const legacy = "former-x64-v1.zip"
	const oldPattern = "former-x64-*.zip"
	for _, tc := range []struct {
		name, legacyPattern string
		files               []string
		want                string
	}{
		{"other product", "", []string{legacy}, ""},
		{"wrong architecture", "", []string{"tool-arm64-v1.zip"}, ""},
		{"declared old name", oldPattern, []string{legacy}, legacy},
		{"current name wins", oldPattern, []string{legacy, primary}, primary},
		{"ambiguous current", oldPattern, []string{primary, legacy, "tool-x64-debug-v1.zip"}, ""},
		{"ambiguous historical", oldPattern, []string{legacy, "former-x64-debug-v1.zip"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := spec.Spec{Asset: spec.AssetRule{Kind: "zip", Pattern: "tool-x64-*.zip", LegacyPattern: tc.legacyPattern}}
			r := artifact.Release{TagName: "v1"}
			for _, name := range tc.files {
				r.Assets = append(r.Assets, artifact.Asset{Name: name, URL: "https://example.invalid/" + name})
			}
			got, err := pickHosted(s, r, "")
			if (err != nil) != (tc.want == "") || got.Name != tc.want {
				t.Fatalf("pickHosted = %q, %v; want %q", got.Name, err, tc.want)
			}
		})
	}
}

func TestHostedBrokenPrimaryDoesNotSelectOldName(t *testing.T) {
	s := spec.Spec{Asset: spec.AssetRule{Kind: "zip", Pattern: "new.zip", LegacyPattern: "old.zip"}}
	r := artifact.Release{TagName: "v1", Assets: []artifact.Asset{
		{Name: "new.zip"}, {Name: "old.zip", URL: "https://example.invalid/old.zip"},
	}}
	if a, err := pickHosted(s, r, ""); err == nil {
		t.Fatalf("primary has no download URL; picked %q", a.Name)
	}
}
