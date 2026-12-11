package dataroot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func bindingFile() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "guixu.bind"), nil
}

var startupBinding, _ = Binding()

// Binding reads the declaration for the next launch, not the running session.
func Binding() (string, error) {
	path, err := bindingFile()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return bindingTarget(string(b))
}

func bindingTarget(s string) (string, error) {
	s = filepath.Clean(strings.TrimSpace(s))
	if !filepath.IsAbs(s) || filepath.Dir(s) == s || strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("请输入数据目录的完整绝对路径，不能使用磁盘根目录")
	}
	return s, nil
}

// SetBinding updates only guixu.bind. It never creates, moves or removes the data directory.
func SetBinding(target string) error {
	path, err := bindingFile()
	if err != nil {
		return err
	}
	return writeBinding(path, target)
}

func writeBinding(path, target string) error {
	if target == "" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir, err := bindingTarget(target)
	if err != nil {
		return err
	}
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return fmt.Errorf("目标不是目录：%s", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".guixu-bind-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(dir)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
