package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"guixu/internal/hotkey"
	"guixu/internal/platform/windows/globalkeys"
	"guixu/internal/spec"
)

// startConfiguredHotkeys only starts a listener for explicitly configured spec actions.
func startConfiguredHotkeys(root string, run func(string, string) (bool, string)) (func(), error) {
	bindings, err := configuredBindings(root, run)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return func() {}, nil
	}
	return globalkeys.Start(bindings)
}

func configuredBindings(root string, run func(string, string) (bool, string)) ([]hotkey.Binding, error) {
	path := filepath.Join(root, "hotkeys.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []struct {
		Combo      string
		SoftwareID string
		Verb       string
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if entries == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return nil, fmt.Errorf("%s: 需要单个 JSON 数组", path)
	}
	reg := hotkey.New()
	for i, e := range entries {
		s, ok := spec.Get(e.SoftwareID)
		if !ok {
			return nil, fmt.Errorf("%s 第 %d 项：未知软件 %q", path, i+1, e.SoftwareID)
		}
		found := false
		for _, a := range s.Actions {
			if a.Verb != e.Verb {
				continue
			}
			found = true
			err := reg.RegisterAction(s.ID, e.Combo, a.Label, func() {
				if ok, msg := run(s.ID, a.Verb); !ok {
					log.Printf("热键 %s (%s/%s)：%s", e.Combo, s.ID, a.Verb, msg)
				}
			})
			if err != nil {
				return nil, fmt.Errorf("%s 第 %d 项：%w", path, i+1, err)
			}
			break
		}
		if !found {
			return nil, fmt.Errorf("%s 第 %d 项：%s 没有声明动作 %q", path, i+1, s.ID, e.Verb)
		}
	}
	return reg.List(), nil
}
