//go:build windows

package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"guixu/internal/platform/windows/procexec"
)

// Apply 把运行中的归墟自己换掉：先给当前 exe 改名让位，再让新件顶到原路径。
//
// 为什么改名而不是直接覆盖：Windows 不许写开正在执行的映像文件，
// **但允许给它改名**（映像节跟着旧名字走，进程照常运行到退出）。
// 于是序列只有两步，且第二步失败能把第一步倒回去：
//
//	exe → exe.old        （改名让位）
//	new → exe            （新件顶位）
//
// 任一步失败都不留"半新半旧"：盘上任何时刻要么旧版在原位、要么新版在原位。
// 回滚也失败时**如实报出旧版暂存位置**，绝不假装成功。
// 旧的 .old 由下一次启动早期 Cleanup 清掉（本进程还攥着自己的映像，删不动）。
func Apply(exePath, newExePath string) error {
	if exePath == "" || newExePath == "" {
		return errors.New("Apply 需要当前的 exe 路径与已下载的新件路径")
	}
	old := OldPath(exePath)
	// 上一次的暂存必须先清掉，否则改名无处可去。
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理上次更新残留的 %s 失败：%w", filepath.Base(old), err)
	}
	if err := procexec.MoveOver(exePath, old); err != nil {
		return fmt.Errorf("给当前程序改名让位失败（新件未动，当前版本不受影响）：%w", err)
	}
	if err := procexec.MoveOver(newExePath, exePath); err != nil {
		if rb := procexec.MoveOver(old, exePath); rb != nil {
			return fmt.Errorf("新件顶位失败（%v），且旧版回位也失败（%v）："+
				"旧版暂存在 %s，请手动把它改回原名或重新安装归墟",
				err, rb, old)
		}
		return fmt.Errorf("新件顶位失败，已回滚到当前版本：%w", err)
	}
	return nil
}

// Relaunch 以分离进程拉起新 exe（GUI 无参即开界面，同参数不传），
// 并带上 RelaunchEnv 交接标记——新实例据此对单实例锁**等待旧进程退出**（≤5s），
// 而不是误判"另一份在跑"直接退出。拉起成功即返回，调用方负责随即退出。
func Relaunch(exePath string) error {
	if exePath == "" {
		return errors.New("Relaunch 需要新 exe 的路径")
	}
	return procexec.StartDetached(exePath, childEnv(os.Environ()))
}

// childEnv 给新实例的环境变量表追加交接标记（纯函数，测试直打；
// 复制一份再追加，就地改写会污染调用方递来的 os.Environ() 底层数组）。
func childEnv(environ []string) []string {
	return append(append([]string{}, environ...),
		RelaunchEnv+"="+strconv.Itoa(os.Getpid()))
}
