// Package systemtools opens a fixed list of interactive Windows configuration tools.
package systemtools

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func target(id, system, win string) (string, []string, error) {
	path := func(name string) string { return filepath.Join(system, name) }
	switch id {
	case "hosts":
		return path("notepad.exe"), []string{path(`drivers\etc\hosts`)}, nil
	case "network":
		return path("control.exe"), []string{path("ncpa.cpl")}, nil
	case "env":
		return path("rundll32.exe"), []string{path("sysdm.cpl") + ",EditEnvironmentVariables"}, nil
	case "control":
		return path("control.exe"), nil, nil
	case "regedit":
		return filepath.Join(win, "regedit.exe"), nil, nil
	case "firewall":
		return path("control.exe"), []string{path("firewall.cpl")}, nil
	case "compmgmt":
		return path("mmc.exe"), []string{path("compmgmt.msc")}, nil
	default:
		return "", nil, fmt.Errorf("未知系统工具：%q", id)
	}
}

// Open only launches the selected UI. Windows handles any required consent.
func Open(id string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	win, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	exe, args, err := target(id, system, win)
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(system)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, file, params, dir, windows.SW_SHOWNORMAL)
}
