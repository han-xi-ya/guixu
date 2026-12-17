package main

import (
	"guixu/internal/engine"
	"guixu/internal/ui"
)

// 装配层的映射：引擎的数据 → 界面的行。
//
// 为什么必须有一层显式映射（而不是让界面直接吃 engine 的类型）：
// 依赖方向判据禁止 `internal/ui → internal/engine` —— 界面只读数据、不调引擎。
// 于是"引擎算好的事实"要由装配层逐字段搬进界面的行结构。
//
// **字段名一一对应、无转换**是刻意的（对照清单第 4 节第 5 条：数值与 URL 只在后端算一次）：
// 这里出现任何加工，就说明口径开始分叉了。

func rowsToUI(rs []engine.RemoteRow) []ui.VersionRow {
	out := make([]ui.VersionRow, 0, len(rs))
	for _, r := range rs {
		out = append(out, ui.VersionRow{
			Version:          r.Version,
			Tag:              r.Tag,
			Pre:              r.Pre,
			SizeBytes:        r.SizeBytes,
			SizeText:         r.SizeText,
			Published:        r.Published,
			DigestHex:        r.DigestHex,
			DigestText:       r.DigestText,
			Asset:            r.Asset,
			Packages:         r.Packages,
			InstalledPackage: r.InstalledPackage,
			ArchText:         r.ArchText,
			FormText:         r.FormText,
			ReleaseURL:       r.ReleaseURL,
			Installed:        r.Installed,
			Active:           r.Active,
			Running:          r.Running,
			BlockedNote:      r.BlockedNote,
			UptimeText:       r.UptimeText,
			InstallSizeText:  r.InstallSizeText,
			DataDirText:      r.DataDirText,
		})
	}
	return out
}
