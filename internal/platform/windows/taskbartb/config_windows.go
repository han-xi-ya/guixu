//go:build windows

package taskbartb

import "errors"

// ———— 预留配置接口（方案 C → 方案 B 的升级位）————
//
// 本期（方案 C）只接线「启停」：透明度、颜色、模式等详细配置在 TaskbarTB
// 自己的托盘 GUI 里调，归墟不复制一套配置界面，也不去逆向写它的 INI。
//
// 下面两个符号是方案 B 的明确扩展点，当前**没有任何调用方**：
//
//   - Config：TaskbarTB INI 的归墟侧镜像（键位口径 Mode / Color / Opacity /
//     MaximizedMode / TrayMode / HideTrayIcon / AutoReapply…，实测见机主提供
//     的 1.0.0.0；它的运行期目录在 %APPDATA%\TaskbarTB）；
//   - BuildINI：把 Config 序列化成 INI 字节。
//
// 升级路径（另开任务做，勿在本期顺手写）：BuildINI 填实现 → Start 前把 INI
// 写进释放目录并让 TaskbarTB 读它 → 页面上在「启停」卡片旁加配置表单卡片。
// INI 的确切格式/落点要先实测 TaskbarTB 自己的读写行为再定，不凭猜测生成。

// ErrConfigNotWired 说明配置写回尚未接线（方案 B 未做，这是事实而非占位失败）。
var ErrConfigNotWired = errors.New("taskbartb: INI 配置写回属方案 B 预留位，本期未实现")

// Config 是 TaskbarTB 任务栏外观的配置镜像（预留，不生效）。
type Config struct {
	Mode    string // 透明模式（TaskbarTB 托盘里的 Mode 档）
	Color   string // 任务栏底色
	Opacity int    // 透明度 0-255（0 = 全透明）
}

// BuildINI 是预留的 INI 序列化位：方案 B 落地前一律报 ErrConfigNotWired，
// 绝不产出"看着像但没验证过"的配置字节。
func BuildINI(Config) ([]byte, error) { return nil, ErrConfigNotWired }
