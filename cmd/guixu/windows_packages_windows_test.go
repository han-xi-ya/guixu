package main

import "testing"

func TestWindowsPackageLaunchTarget(t *testing.T) {
	p := windowsPackage{family: "Example.App_publisher"}
	id := p.family + "!Editor.Desktop"
	for _, tc := range []struct {
		name string
		s    packageSnapshot
		want string
	}{
		{"installed", packageSnapshot{Family: p.family, Version: "1.2.3.0", AppID: id}, `shell:AppsFolder\` + id},
		{"not installed", packageSnapshot{}, ""},
		{"only Store edition installed", packageSnapshot{StoreVersion: "2.3"}, ""},
		{"no Start entry", packageSnapshot{Family: p.family, Version: "1"}, ""},
		{"other publisher", packageSnapshot{Family: p.family, Version: "1", AppID: "Example.App_other!Editor"}, ""},
		{"different registration", packageSnapshot{Family: "Example.App_other", Version: "1", AppID: id}, ""},
		{"path instead of application", packageSnapshot{Family: p.family, Version: "1", AppID: p.family + `!Editor\helper.exe`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.s.launchTarget(p); got != tc.want {
				t.Errorf("launch target = %q; want %q", got, tc.want)
			}
		})
	}
}
