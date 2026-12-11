package ledger

import "fmt"

// SizeText 是**全仓唯一**的体积格式化口径。
//
// 为什么放在 ledger 这一层（而不是 engine 或 ui）：
//   - 依赖方向判据禁止 `internal/ui → internal/engine`（界面只读数据，不调引擎），
//     所以格式化函数放 engine 里，界面就只能自己再抄一份 ——
//     **实测就抄了**：`internal/ui/home.go` 里曾有一份私有 `humanBytes`，
//     与 `engine.HumanBytes` 逐字重复。两份口径迟早会飘（一处 1024、一处 1000）。
//   - ledger 在 engine 与 ui 的**下面**，两边都能合法调用，实现只有一份。
//
// 单位口径：按 1024 进位、写作 MiB/KiB（与 `engine.HumanBytes` 历史读数一致，
// 也与账本里 `bytes` 字段的实际字节数同一把尺）。
// 旧实现屏上的「约 2.0 MB」用的是 1024 除但标 "MB" —— 那是它的历史怪癖，
// 归墟**不继承**：同一个数在两个地方标两种单位，比标错更难查。
// 话术前缀（约 / 至少 / 未统计完）由取数侧决定，本函数只管数字与单位。
func SizeText(n int64) string {
	switch {
	case n < 0:
		// 负数不是"很大的数"，也不是 0 —— 是上游算错了，明说。
		return fmt.Sprintf("字节数异常(%d)", n)
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
