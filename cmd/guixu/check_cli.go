//go:build !guixu_gui

package main

import (
	"fmt"
	"os"

	"guixu/internal/gates"
)

// runCheck 跑全部地基判据。
//
// **跳过必须显式写出来**（红线 E3）：跳过不等于通过。
// 有任何一条红 ⇒ 退出码 1，让 CI 或人当场看见。
func runCheck() error {
	results := gates.All()
	// 体积闸单独跑（它需要产物在）
	results = append(results, gates.ExeBudget())

	failed := 0
	skipped := 0
	for _, r := range results {
		fmt.Println(r.String())
		switch {
		case r.Skipped:
			skipped++
		case !r.OK:
			failed++
		}
	}
	fmt.Fprintf(os.Stderr, "——\n判据 %d 条：失败 %d 条，跳过 %d 条\n",
		len(results), failed, skipped)
	if failed > 0 {
		return fmt.Errorf("%d 条判据没过", failed)
	}
	return nil
}
