//go:build !windows

package selfupdate

import "errors"

// 归墟只发布 Windows 单 exe；非 Windows 平台上执行链路没有意义，
// 如实报错而不是演一个跑不通的替换。

// Apply 在非 Windows 上不可用。
func Apply(exePath, newExePath string) error {
	return errors.New("自更新替换仅在 Windows 上受支持")
}

// Relaunch 在非 Windows 上不可用。
func Relaunch(exePath string) error {
	return errors.New("自更新重启仅在 Windows 上受支持")
}
