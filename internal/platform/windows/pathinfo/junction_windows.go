package pathinfo

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Junction creates a new directory mount point. It needs no symlink privilege.
func Junction(link, target string) error {
	volume := filepath.VolumeName(target)
	if !filepath.IsAbs(target) || len(volume) != 2 || volume[1] != ':' {
		return errors.New("目录联接目标必须是本机盘符下的绝对路径")
	}
	sub, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		return err
	}
	printName, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	buf := make([]byte, 16+2*(len(sub)+len(printName)))
	if len(buf) > windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE {
		return errors.New("目录联接路径过长")
	}
	binary.LittleEndian.PutUint32(buf, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(buf[4:], uint16(len(buf)-8))
	binary.LittleEndian.PutUint16(buf[10:], uint16(2*(len(sub)-1)))
	binary.LittleEndian.PutUint16(buf[12:], uint16(2*len(sub)))
	binary.LittleEndian.PutUint16(buf[14:], uint16(2*(len(printName)-1)))
	for i, c := range sub {
		binary.LittleEndian.PutUint16(buf[16+2*i:], c)
	}
	for i, c := range printName {
		binary.LittleEndian.PutUint16(buf[16+2*(len(sub)+i):], c)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	err = setJunction(name, buf)
	if err != nil {
		return errors.Join(err, RemoveDir(link))
	}
	return nil
}

func setJunction(name *uint16, buf []byte) error {
	fd, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(fd)
	var n uint32
	return windows.DeviceIoControl(fd, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &n, nil)
}
