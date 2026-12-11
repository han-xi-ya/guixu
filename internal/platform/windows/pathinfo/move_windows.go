package pathinfo

import "golang.org/x/sys/windows"

// MoveNew publishes a file on the same volume without replacing an existing name.
func MoveNew(src, dst string) error {
	from, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}
