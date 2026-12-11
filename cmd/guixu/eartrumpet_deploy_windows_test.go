package main

import (
	"context"
	"strings"
	"testing"
)

func TestEarDeployment(t *testing.T) {
	p := windowsPackages[1]
	const version = "2.3.0.20"
	doc := `<AppInstaller xmlns="http://schemas.microsoft.com/appx/appinstaller/2017/2" Uri="` + earOfficialManifest + `" Version="2.3.0.20"><MainBundle Name="40459File-New-Project.EarTrumpet" Version="2.3.0.20" Publisher="CN=File-New-Project, O=File-New-Project, L=Purcellville, S=Virginia, C=US" Uri="https://install.eartrumpet.app/master/test.appxbundle"/></AppInstaller>`
	empty := packageSnapshot{}
	old := packageSnapshot{Family: p.family, Version: "2.3.0.19"}
	installed := packageSnapshot{Family: p.family, Version: version}
	for _, tc := range []struct {
		name               string
		before, now, after packageSnapshot
		doc                string
		called, success    bool
	}{
		{"install", empty, empty, installed, doc, true, true}, {"upgrade", old, old, installed, doc, true, true},
		{"store", empty, packageSnapshot{StoreVersion: "1.0.0.0"}, installed, doc, false, false},
		{"changed", empty, old, installed, doc, false, false}, {"already current", installed, installed, installed, doc, false, false},
		{"failed readback", old, old, old, doc, true, false}, {"changed manifest", empty, empty, installed, strings.ReplaceAll(doc, version, "2.3.0.21"), false, false},
		{"foreign dependency", empty, empty, installed, strings.Replace(doc, "</AppInstaller>", `<Dependencies><Package Name="Fake"/></Dependencies></AppInstaller>`, 1), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := earDeploy(context.Background(), p, tc.before, version, func(context.Context, string) ([]byte, error) { return []byte(tc.doc), nil }, func(context.Context, windowsPackage) (packageSnapshot, error) {
				if called {
					return tc.after, nil
				}
				return tc.now, nil
			}, func(_ context.Context, b []byte) error {
				called = true
				_, err := earDeploymentXML(b, version)
				return err
			})
			if called != tc.called || (err == nil) != tc.success {
				t.Fatalf("called=%v err=%v", called, err)
			}
		})
	}
}
