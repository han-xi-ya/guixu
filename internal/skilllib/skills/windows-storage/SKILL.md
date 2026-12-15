---
name: windows-storage
requires-mcp: true
description: Windows 磁盘空间取证与清理——"C盘满了""腾地方""谁吃了我空间""把 WSL/Docker 的 vhdx 缩一缩""卸载残留""影子副本占盘"。先只读扫描定位大户，再出"热点处置表"（证据/收益/风险/回滚）由用户勾选执行；一切删除有出处，系统目录只走官方入口。不适用于：把桌面/文档等用户目录整体迁出 C 盘（windows-pc-care D 线）、归墟托管软件自己的版本目录（归墟软件管理自理）。
---

# 磁盘空间取证（C 盘救援）

总纪律：**先扫描后动手；每一笔删除说得出出处；"越删越大"的目录（WinSxS、Installer）只走官方入口。** 扫描只读可直接跑；处置按风险档递进，逐条报"证据 / 预期收益 / 风险 / 回滚"。

## 阶段 0 · 水位（先定量）

`guixu_sysinfo` volumes 段：各盘剩余/总量。判档：
- C 盘剩余 <10%：急症——Windows 更新、崩溃 dump、页面文件扩张都会失败，**先腾 ≥15GB 恢复呼吸**再做深度清理。
- 10–20%：常规清理+考虑迁移（转 pc-care D 线）。
- 只有数据盘满：跳过系统面，直接阶段 1 的"用户大户"组。

## 阶段 1 · 找大户（全只读）

```powershell
# 一级快扫：C 根各目录体量（robocopy 只列不拷，比 Get-ChildItem 递归稳）
foreach ($d in (Get-ChildItem C:\ -Directory -Force -EA SilentlyContinue)) {
  $s = robocopy $d.FullName NULL /L /E /BYTES /NFL /NDL /NJH /XJ /R:0 /W:0 |
       Select-String 'Bytes\s*:' | Select -Last 1
  "{0,16} {1}" -f $s, $d.FullName
}
# 用户档案内热点（AppData 大户排行）
Get-ChildItem "$env:LOCALAPPDATA","$env:APPDATA" -Directory -EA SilentlyContinue | ForEach-Object {
  $mb = (Get-ChildItem $_.FullName -Recurse -File -Force -EA SilentlyContinue | Measure-Object Length -Sum).Sum/1MB
  if ($mb -gt 500) { "{0,8:N0} MB {1}" -f $mb, $_.FullName } } | Sort-Object -Descending
```
扫出的大户逐个进 references/hotspots.md 对照处置；表里没有的按"是什么→谁写的→能不能挪"三问现场判。

## 阶段 2 · 处置路由（按风险档递进）

| 档 | 内容 | 说明 |
|---|---|---|
| 零风险 | Temp、WER 报告档、投递优化缓存、回收站、浏览器缓存、Minidump 老档 | 直接给命令，用户点头即清 |
| 低风险 | 包管理器缓存（npm/pip/conda/Go/NuGet/Gradle）、应用内缓存（可重建） | 说清"下次用会重下" |
| 需确认 | hiberfil、页面文件迁移、WinSxS ResetBase、影子副本上限、休眠/索引 | 每项列副作用（如 ResetBase 后不能卸旧更新） |
| 转科 | 用户目录整体 → pc-care D 线；WSL/Docker vhdx → references/wsl-docker.md；托管软件目录 → 归墟软件管理 | 别在错误科室动刀 |

## 阶段 3 · 卸载残留（腾完还嫌乱时做）

```powershell
# 注册表卸载表 vs ProgramData/AppData 实际目录对照：程序没了、数据还在=残留候选
$keys = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*','HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*','HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*'
$installed = Get-ItemProperty $keys -EA SilentlyContinue | Select -Expand DisplayName | Where {$_}
Get-ChildItem C:\ProgramData,"$env:LOCALAPPDATA","$env:APPDATA" -Directory -EA SilentlyContinue |
  Where-Object { $n=$_.Name; -not ($installed | Where-Object { $_ -match [regex]::Escape($n) }) } |
  Select Name,FullName
```
**列出来给用户认**——认得出的残留才删，认不出的宁可留着（可能是绿色软件的家）。

## 收尾

阶段 0 同口径复跑，前后水位对比进结论；每笔操作留"路径 / 释放量 / 能否重建"。空间病根是"数据在长"（下载器、聊天工具、IDE 索引）的，给迁移或改存储路径的建议，转 pc-care D 线。

## 避坑速查

| 现象 | 原因 | 正确做法 |
|---|---|---|
| WinSxS 手动删了子目录 | 组件存储不能手删 | 只走 `Dism /StartComponentCleanup` |
| C:\Windows\Installer 巨大 | MSI 补丁回滚库 | **别删**；要收只挪不删或用官方 `PatchCleaner` 思路=不动 |
| 删完 Temp 软件配置丢了 | 有些程序把临时当持久 | 关程序再清；出问题先恢复该程序 |
| 影子副本占几十 G | 还原点/卷影备份 | `vssadmin list shadowstorage` 定量，上限调整属需确认档 |
| `compact /os` 省一点卡全盘 | 系统压缩换 CPU | 除非 32G eMMC 类小盘，不推荐 |
| 清理后 C 盘又涨回去 | 缓存是活的 | 治源头：改应用存储路径/开存储感知 |
