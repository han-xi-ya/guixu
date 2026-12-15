---
name: windows-triage
requires-mcp: true
description: Windows 系统急诊——蓝屏/意外重启归因、程序崩溃与"未响应"取证、开机慢与休眠唤醒异常定位。当用户说"蓝屏了""自动重启""软件闪退/崩了""点没反应卡死""开机特别慢""合盖不睡/包里发烫""睡不醒"时使用。这是"治病"：先找原因再谈处置；驱动升级、BIOS、日常优化、目录迁移走 windows-pc-care。
---

# Windows 系统急诊（蓝屏 / 崩溃 / 启停异常）

总纪律：**先定位后处置——事件日志是证人，dump 是物证，归因没做扎实不许动手。** 取证全部只读可直接跑；处置类（回滚驱动、关自启、改电源/崩溃设置）逐条列"改什么 / 为什么 / 怎么回滚"，用户确认后才执行。

## 阶段 0 · 现场速览（每次急诊的固定开场）

1. **机器面**：`guixu_sysinfo`（`mode:"full"`）——机型/BIOS 版本/OS 构建/磁盘水位/内存水位。磁盘红和内存顶会伪装成"崩溃病"，先看生命体征再听主诉。
2. **时间线锚**：意外断电与重启计划性一眼分：
   ```powershell
   Get-WinEvent -FilterHashtable @{LogName='System'; Id=41,1074,6005,6006,6008} -MaxEvents 20 |
     Select TimeCreated,Id,Message | Format-List
   ```
   41=非正常断电现场记录；6006=正常关机；1074=有人（含更新）发起的重启——**有 1074 的"重启"不是病**。
3. **主诉采集**：发生时在干什么 / 频率 / 起点（对照最近 Windows 更新、新装驱动/软件的时间）：
   ```powershell
   Get-HotPatch 2>$null; Get-CimInstance Win32_QuickFixEngineering | Sort InstalledOn -Desc | Select -First 5 HotFixID,InstalledOn
   ```

## A 线 · 蓝屏与意外重启 → references/bluescreen.md

minidump 清单 + Event 1001 参数 → bugcheck 速查表归类（驱动 / 存储 / 显卡 / 硬件 WHEA / 内核）→ 处置或转科。
铁律浓缩：装过存储/显卡驱动后 0x133/0x139/0x116 → 优先回滚，转 pc-care A 线"已知坏版本"；WHEA uncorrectable 是硬件科，驱动治不了；只有 41 没有 1001 = 硬冻/断电，别去蓝屏驱动堆里找凶手。

## B 线 · 卡死 / 卡顿归因

全局还是局部，用看门狗仪器法判（见 windows-pc-care references/drivers.md 阶段 7，本技能不重复造轮子）；判完按形状转科：
- 微码/固件形状（队列爆表+priv≈0+日志零记录）→ pc-care B 线（BIOS）。
- 磁盘形状（等待态堆积）→ windows-storage 查空间与盘健康。
- 服务/软件形状 → 本技能 C 线抓现行。

## C 线 · 程序崩溃与"未响应" → references/appcrash.md

Event 1000 三要素：**出错模块名+版本**决定科室——应用自身模块=报厂商；ntdll/ucrtbase=堆破坏，十有八九第三方 DLL 注入（杀软/美化/钩子框架）；nvlddmkm/atidxx=显卡驱动科。1001 的 bucket 号可查同症状面。"未响应"是 1002 挂起事件，另路取证。

## D 线 · 开机慢 / 休眠唤醒异常 → references/boot-sleep.md

开机耗时从事件日志量（EventLog 100 收尾事件），先关"快速启动"再诊断——半休眠会把驱动问题藏起来；睡不进去 `powercfg /requests` 看谁持锁；包里发烫/乱醒 `wake_armed` 数设备；S0 现代待机机器用 sleepstudy 报告定案。

## 收尾（每次急诊都要）

- 结论三段式：**现象 → 证据（事件号/dump 文件名/报告指标）→ 处置**（本技能执行，或写明转 pc-care 哪条线 / windows-storage / 硬件送修）。
- 偶发抓不住现行：架仪器等（看门狗、WER 归档、Verbose 事件），不许靠猜开药。
- 新踩的坑回写本机已安装技能目录对应 references 的"避坑"节；机上有归墟源码仓时同步内置库 `internal/skilllib/skills/windows-triage/`。

## 避坑速查（跨线通用）

| 现象 | 原因 | 正确做法 |
|---|---|---|
| 有 41 无 1001 | 硬冻/断电，没来得及写 dump | 走卡死取证法，别翻蓝屏驱动 |
| BugcheckCode=0 | 断电记录，不是蓝屏 | 查电源/电池/插线板再谈系统 |
| 每次都是同模块崩溃 | 应用自身缺陷 | 报厂商/查版本回退，别动系统 |
| 崩溃模块是 ntdll | 堆被第三方写坏 | 找注入方（杀软/覆盖层/美化），不是重启资源管理器 |
| "开机慢"但无人等开机 | 快速启动+更新后台的错觉 | 先量事件日志耗时再决定优化项 |
| 处置后没复验 | 急诊没关门 | 同口径重跑阶段 0，前后对比写进结论 |
