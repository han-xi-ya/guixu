package engine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// portable.dbx is a marker, not a database. Upstream's portable profile is
// the sibling data directory. Never merge databases or discard their sidecars.
func checkDBXLocalData(dir string) error {
	path := filepath.Join(dir, "data")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := plainDirs(path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("DBX 版本内含便携数据 %s；请先退出 DBX，将数据备份至版本目录外并核对，再移走旧目录", path)
}

// portableProfileCommand 为标记了 Quirks.PortableProfileDir 的软件构建启动命令：
// 各家共用版本目录外的 `root/<ID>` 作为配置目录，启动前先核对版本目录没有随行数据。
func portableProfileCommand(root, id, exe string, args []string) (*exec.Cmd, error) {
	if err := checkDBXLocalData(filepath.Dir(exe)); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := plainDirs(root); err != nil {
		return nil, err
	}
	profile := filepath.Join(root, id)
	if err := os.Mkdir(profile, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := plainDirs(profile); err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(cmd.Environ(), "DBX_DATA_DIR="+profile)
	return cmd, nil
}
