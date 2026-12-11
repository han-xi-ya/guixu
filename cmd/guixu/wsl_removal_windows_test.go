package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestWSLRemovalFixture(t *testing.T) {
	msi := removalPackage{Kind: "MSI", Name: "Windows Subsystem for Linux", Publisher: "Microsoft Corporation", Version: "2.5.1", ID: "{01234567-89AB-CDEF-0123-456789ABCDEF}"}
	app := removalPackage{Kind: "MSIX", Name: wslAppName, Family: wslAppFamily, Version: "2.5.1.0", ID: wslAppName + "_2.5.1.0_x64__8wekyb3d8bbwe"}
	for _, s := range []struct {
		name   string
		p      removalPackage
		mode   string
		writes int
		ok     bool
	}{
		{"msi", msi, "", 1, true}, {"msix", app, "", 1, true}, {"running", app, "running", 0, false}, {"other session", msi, "host", 0, false}, {"unreadable state", msi, "unknown", 0, false}, {"wrong publisher", msi, "publisher", 0, false}, {"distro", app, "distro", 0, false}, {"ambiguous", msi, "ambiguous", 0, false}, {"changed", msi, "changed", 0, false}, {"unelevated", msi, "unelevated", 0, false}, {"still installed", app, "remains", 1, false}, {"readback failed", msi, "unreadable", 1, false}, {"uninstall failed", app, "failed", 1, false},
	} {
		t.Run(s.name, func(t *testing.T) {
			reads, writes := 0, 0
			run := func(ctx context.Context, exe string, args ...string) (string, error) {
				last := args[len(args)-1]
				switch {
				case exe == removalPS && last == removalInventory:
					reads++
					p := s.p
					if reads == 2 {
						if s.mode == "unreadable" {
							return "", errors.New("inventory unavailable")
						}
						if s.mode != "remains" {
							return "[]", nil
						}
					}
					switch s.mode {
					case "publisher":
						p.Publisher = "Unknown"
					case "distro":
						p.Name = "Ubuntu"
					case "changed":
						p.Version = "2.6.1"
					}
					rows := []removalPackage{p}
					if s.mode == "ambiguous" {
						rows = append(rows, app)
					}
					b, _ := json.Marshal(rows)
					return string(b), nil
				case exe == "wsl.exe" && strings.Join(args, " ") == "--list --running --quiet":
					if s.mode == "unknown" {
						return "", errors.New("unknown")
					}
					if s.mode == "running" {
						return "Ubuntu", nil
					}
				case exe == removalPS && strings.Contains(last, "Get-Process"):
					if s.mode == "host" {
						return "", errors.New("active")
					}
				case exe == removalPS && strings.Contains(last, "IsInRole"):
					if s.mode == "unelevated" {
						return "", errors.New("no admin")
					}
				case exe == "msiexec.exe" && strings.Join(args, " ") == "/x "+msi.ID+" /qn /norestart MSIRESTARTMANAGERCONTROL=Disable MSIRMSHUTDOWN=2":
					writes++
				case exe == removalPS && last == "$ErrorActionPreference='Stop'; Remove-AppxPackage -Package '"+app.ID+"' -ErrorAction Stop":
					writes++
					if s.mode == "failed" {
						return "", errors.New("failed")
					}
				default:
					t.Fatalf("unexpected command: %q %q", exe, args)
				}
				return "", nil
			}
			_, err := removalApply(context.Background(), run, s.p)
			if (err == nil) != s.ok || writes != s.writes || reads != 1+writes {
				t.Fatalf("err=%v writes=%d reads=%d", err, writes, reads)
			}
		})
	}
}
