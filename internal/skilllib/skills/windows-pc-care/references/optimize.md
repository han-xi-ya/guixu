# 可优化项盘点（C 线细则）

原则：**先只读采集，输出三档表（该做/可选/不该动），用户勾选后才动手**；执行序按零风险→低风险；卡顿诉求先走 drivers.md 阶段 7 取证法定位，别把"优化"当安神汤乱喝。

## 采集面（全部只读）

内存水位与磁盘卷用量可先从归墟 MCP `guixu_sysinfo` 一次取齐（memory 段含占用率与 commit，volumes 段含各卷剩余）；物理盘介质/健康不在档案口径、页面文件与策略面档案不管，仍按下表跑：

```powershell
# 1 启动负担
Get-CimInstance Win32_StartupCommand | Select Name,Command,Location
(Get-ScheduledTask | Where State -ne Disabled).Count
# 2 内存与磁盘压力
Get-CimInstance Win32_OperatingSystem | Select TotalVisibleMemorySize,FreePhysicalMemory
Get-PhysicalDisk | Select FriendlyName,MediaType,HealthStatus,Size      # SSD 禁碎片整理只确认TRIM：fsutil behavior query DisableDeleteNotify
# 3 C盘用量分布（找大户，为D线/清理铺路）
Get-ChildItem C:\Users\<u>\AppData\Local,C:\Users\<u> -Directory -ErrorAction SilentlyContinue | ForEach-Object { "{0,10:N0} MB {1}" -f ((Get-ChildItem $_ -Recurse -EA SilentlyContinue | Measure Length -Sum).Sum/1MB), $_.FullName } | Sort -Descending | Select -First 20
# 4 电源与休眠
powercfg /getactivescheme; powercfg /a; (Get-Item C:\hiberfil.sys -Force -EA SilentlyContinue).Length
# 5 虚拟内存
Get-CimInstance Win32_PageFileUsage; (Get-CimInstance Win32_ComputerSystem).AutomaticManagedPagefile
# 6 系统盘健康与还原点占用
vssadmin list shadowstorage
# 7 更新与驱动策略
(Get-ItemProperty "HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate" -EA SilentlyContinue).PSObject.Properties
# 8 现代待机/USB省电（笔记本）
powercfg /energy  # 生成报告，取 warnings
```

## 判定库（收益 → 动作 → 风险）

**该做（通用安全）**
- WinSxS 组件清理：`Dism /Online /Cleanup-Image /StartComponentCleanup /ResetBase`（ResetBase 后不能卸累积更新，更新稳定运行 ≥1 周再做）。
- 临时文件与交付优化缓存：storage sense 或 `cleanmgr /sageset`；`Delivery Optimization` 缓存。
- C 盘大户指向 AppData 缓存类目录 → 迁 D 线或应用内改存储路径（聊天工具、下载器、IDE 索引）。
- SSD：确认 TRIM 开（DisableDeleteNotify=0）、**不做**碎片整理、剩余空间 >15%。

**可选（按机器与用法）**
- 休眠文件：不睡又留 hiberfil（台式常可省 `hiberfil.sys` 全量或改 `powercfg /h /type reduced`）；笔记本慎用。
- 视觉特效：`sysdm.cpl` 性能调整为"自定义"保留字体平滑；低配机收益明显。
- 电源计划：游戏/工作站机用"高性能"；平衡+正确 C-State 通常已够，**别乱上"终极性能"**（笔记本耗电发热）。
- 启动项/计划任务：逐条看 publisher，禁第三方自启（更新器、云盘、远控）；微软与厂商固件类慎禁。
- Windows 遥测/广告/预装：组策略或设置里收口，属口味项。
- Game Bar/GameDVR 后台录制：不录屏就关（`注册表 AllowAutoCapture=0` + 设置关开关）。
- 搜索索引：范围缩到常用目录；全盘索引在机械盘上是卡顿源。
- 虚拟内存：内存 ≥32G 可改固定值放非系统盘；<16G 保持系统管理。

**不该动（常见毒鸡汤）**
- "服务大扫除"模板禁用一堆 Windows 依赖服务（打印、蓝牙栈连锁反应）。
- 注册表"加速"玄学（网络吞吐、MenuShowDelay 之类装饰项可以，宣称提速的多数无效）。
- 第三方"内存压缩/清理"工具（反而制造 working set 抖动）。
- 对 NVMe 跑磁盘碎片整理。
- 关 Windows Update 服务（安全债）；要控节奏用"按连接暂停"或延迟策略。

## 输出模板

| # | 项 | 现状证据 | 预期收益 | 风险 | 档 | 回滚 |
|---|---|---|---|---|---|---|

档 ∈ {该做, 可选, 不该动}；逐条给证据数值，不给"据说""可能"。

## 复验

优化后跑同口径采集对比（C 盘可用、启动耗时 `bootstat`、GAP 计数）；改动清单和结论落用户工程文档或答复里，新坑回写本文件。
