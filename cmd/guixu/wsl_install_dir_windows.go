package main

import (
	"errors"
	"os"
	"path/filepath"
)

func readInstallBase(pref string) (string, error) {
	data, err := os.ReadFile(pref)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("默认目录文件为空；请重新保存或清除")
	}
	return string(data), nil
}

func saveInstallBase(pref, base string) error {
	if base == "" {
		err := os.Remove(pref)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := lifecycleTarget(base, ""); err != nil {
		return err
	}
	dir := filepath.Dir(pref)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".wsl-install-dir-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(base)
	err = f.Close()
	if writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), pref)
}

func planInstall(pref, override, id string) (lifecycleAction, error) {
	base := override
	if base == "" {
		var err error
		base, err = readInstallBase(pref)
		if err != nil {
			return lifecycleAction{}, err
		}
	}
	target, err := lifecycleTarget(base, id)
	if err != nil {
		return lifecycleAction{}, err
	}
	return lifecycleAction{kind: "安装发行版", id: id, base: target}, nil
}
