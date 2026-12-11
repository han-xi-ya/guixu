package main

import (
	"context"
	"os"
	"os/user"
	"strings"
	"testing"
	"time"
)

// Compile with go test -c. The portable test executable needs no Go installation
// inside Windows Sandbox. Normal tests and the read-only preflight never deploy.
func TestOfficialPackageAcceptance(t *testing.T) {
	mode := os.Getenv("GUIXU_PACKAGE_ACCEPTANCE")
	switch mode {
	case "":
		t.Skip("requires explicit preflight or sandbox mode")
	case "preflight", "inspect":
	case "sandbox":
		u, err := user.Current()
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(u.Username, `\`)
		if !strings.EqualFold(parts[len(parts)-1], "WDAGUtilityAccount") {
			t.Fatal("deployment refused outside the Windows Sandbox account")
		}
	default:
		t.Fatal("unknown GUIXU_PACKAGE_ACCEPTANCE mode")
	}
	for _, p := range windowsPackages {
		t.Run(p.id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			before, err := queryWindowsPackage(ctx, p)
			if err != nil {
				t.Fatal("current-user registration:", err)
			}
			if mode == "sandbox" && (before.Version != "" || before.StoreVersion != "" || before.Family != "") {
				t.Fatal("refusing to modify an existing installation")
			}
			switch p.id {
			case "nanazip":
				rs, err := nanaList(ctx)
				if err != nil {
					t.Fatal("official releases:", err)
				}
				t.Logf("official stable %s, registered %q", rs[0].version, before.Version)
				if mode == "inspect" {
					a := rs[0]
					body, err := nanaGet(ctx, a.url())
					if err != nil {
						t.Fatal(err)
					}
					defer body.Close()
					f, err := os.CreateTemp(t.TempDir(), "inspect-*.msixbundle")
					if err != nil {
						t.Fatal(err)
					}
					err = a.copyVerified(f, body)
					closeErr := f.Close()
					if err != nil {
						t.Fatal(err)
					}
					if closeErr != nil {
						t.Fatal(closeErr)
					}
					if err := nanaInspect(f.Name(), a.version); err != nil {
						t.Fatal(err)
					}
					t.Log("verified bytes and inner/outer identities; no deployment")
					return
				}
				if mode == "preflight" {
					return
				}
				if len(rs) < 2 || rs[1].order >= rs[0].order {
					t.Fatal("need two distinct stable versions to test upgrade")
				}
				for _, step := range []struct {
					from string
					to   nanaRelease
				}{{"", rs[1]}, {rs[1].version, rs[0]}, {rs[0].version, nanaRelease{}}} {
					msg, err := nanaDeploy(ctx, p, step.from, step.to, true)
					if err != nil {
						t.Fatal(err)
					}
					t.Log(msg)
				}
			case "eartrumpet":
				data, err := earManifestBytes(ctx, p.installURL)
				if err != nil {
					t.Fatal("official manifest:", err)
				}
				v, err := parseEarVersion(data)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = earDeploymentXML(data, v); err != nil {
					t.Fatal("deployment manifest:", err)
				}
				t.Logf("official direct %s, registered %q, store %q", v, before.Version, before.StoreVersion)
				if mode == "inspect" {
					if err := inspectEarOfficial(ctx, data, v, t.TempDir()); err != nil {
						t.Fatal(err)
					}
					t.Log("verified direct bundle identity and Windows Authenticode signature; no deployment")
				}
				if mode != "sandbox" {
					return
				}
				msg, err := earDeploy(ctx, p, before, v, earManifestBytes, queryWindowsPackage, earWindowsInstall)
				if err != nil {
					t.Fatal(err)
				}
				t.Log(msg)
				msg, err = earRemove(ctx, p, v, earRemoveRegistered, queryWindowsPackage)
				if err != nil {
					t.Fatal(err)
				}
				t.Log(msg)
			default:
				t.Fatalf("missing acceptance scenario for %s", p.id)
			}
		})
	}
}
