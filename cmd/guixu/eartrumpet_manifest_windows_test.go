package main

import (
	"strings"
	"testing"
)

func TestEarManifest(t *testing.T) {
	const doc = "\ufeff" + `<AppInstaller><MainBundle Name="40459File-New-Project.EarTrumpet" Publisher="CN=File-New-Project, O=File-New-Project, L=Purcellville, S=Virginia, C=US" Uri="https://install.eartrumpet.app/demo.appxbundle" Version="2.3.0.20"/></AppInstaller>`
	if got, err := parseEarVersion([]byte(doc)); err != nil || got != "2.3.0.20" {
		t.Fatal(got, err)
	}
	for _, pair := range [][2]string{{"CN=File-New", "CN=Other"}, {"40459File", "Other"}, {"https://install.", "https://else."}, {"2.3.0.20", "2.3.0.99999"}} {
		if _, err := parseEarVersion([]byte(strings.Replace(doc, pair[0], pair[1], 1))); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
	for _, c := range [][2]string{{"2.3.0.9", "可更新"}, {"2.3.0.20", "已是"}, {"2.3.1.0", "高于"}, {"bad", "无法比较"}} {
		if !strings.Contains(earComparison(c[0], "2.3.0.20"), c[1]) {
			t.Fatal(c)
		}
	}
}
