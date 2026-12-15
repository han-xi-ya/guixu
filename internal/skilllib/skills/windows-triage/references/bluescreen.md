# 蓝屏与意外重启取证（A 线细则）

核心：蓝屏不是病名，是症状。先拿到 **bugcheck 码 + 出错模块**，再谈处置；拿不到物证就承认"未归因"。

## 现场物证清单（只读）

```powershell
# 1 minidump 时间戳清单（文件名含日期）
Get-ChildItem C:\Windows\Minidump -EA SilentlyContinue | Sort LastWriteTime -Desc | Select Name,LastWriteTime,Length
# 2 崩溃历史（1001=蓝屏文字摘要，含 bugcheck 参数）
Get-WinEvent -FilterHashtable @{LogName='System'; ProviderName='Microsoft-Windows-WER-SystemErrorReporting'} -MaxEvents 10 -EA SilentlyContinue |
  Select TimeCreated,Id,Message | Format-List
# 3 上次崩溃码（注册表断电记录）
(Get-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Control\CrashControl").CrashDumpEnabled
Get-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Control\Windows" -EA SilentlyContinue | Select ErrorMode
# 4 WHEA 硬件错误面（与蓝屏分科！）
Get-WinEvent -FilterHashtable @{LogName='System'; ProviderName='Microsoft-Windows-WHEA-Logger'} -MaxEvents 10 -EA SilentlyContinue |
  Select TimeCreated,Id,LevelDisplayName | Format-Table -Auto
```

## bugcheck 速查表（码 → 科室 → 首查）

| 码 | 含义 | 科室 | 首查 |
|---|---|---|---|
| 0x50 PAGE_FAULT_IN_NONPAGED_AREA | 内核访问坏内存/坏驱动 | 驱动或内存 | 出错模块名；无模块→ `mdsched` / 拔条交叉测 |
| 0x3B SYSTEM_SERVICE_EXCEPTION | 服务例程异常 | 驱动 | 参数1=异常码（0xC0000005=访存坏） |
| 0x139 KERNEL_SECURITY_CHECK_FAILURE | 内核结构被写坏 | 驱动（存储类高发） | 近期动过 iaStorVD/存储栈？→ pc-care A 线已知坏版本 |
| 0x133 DPC_WATCHDOG_VIOLATION | DPC 超时=某驱动卡住内核 | 驱动（网卡/WiFi/存储常见） | 出错模块直接点名 |
| 0x116 VIDEO_TDR_FAILURE | 显卡挂死恢复失败 | GPU | nvlddmkm/atidxx；伴随画面冻结=显存/供电嫌疑 |
| 0x124 WHEA_UNCORRECTABLE_ERROR | 硬件报错 | 硬件 | 电压/超频/PCIe/M.2 温度，**别拿驱动更新治它** |
| 0x7F UNEXPECTED_KERNEL_MODE_TRAP | 内核双 fault | 内存/超频/驱动 | 参数0=0x8 栈溢出嫌疑 |
| 0xEF PAGE_FAULT_IN_NONPAGED + 进程为 ntoskrnl | 内核页 | 内存 | 同 0x50 |
| 0xC2/0x19 BAD_POOL | 堆破坏 | 第三方驱动 | 装过什么钩子/过滤驱动（杀软、虚拟网卡） |

## 有 WinDbg 时的正路

```
!analyze -v          ; 直接给 FAILURE_BUCKET_ID 与嫌疑驱动
lmvm <模块名>        ; 版本与日期，对照厂商 changelog
```
没装调试器不硬装：1001 事件的 Message 文本 + 上表足够归因到"科室+嫌疑驱动"；确需 dump 深挖再谈 WinDbg。

## 取证面加固（偶发不复发时）

```powershell
# 保留完整 dump 面（默认 minidump 够归因；反复无解再升）
Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Control\CrashControl" -Name CrashDumpEnabled -Value 1 -Type DWord  # Active/Complete，需重启生效+足够盘空间
# 关掉"自动重新启动"让蓝屏停在屏上（现场读码）
wmic recoveros set AutoReboot = False
```
两条都是变更，按纪律先报"改什么/回滚"再动手。

## 处置路由

- 点名驱动 → pc-care A 线：查该版本是否"已知坏"，回滚或换官方版（pnputil 口径）。
- 存储栈（VMD/RST）→ 最高风险档，boot-start 安全网全套（pc-care drivers.md 阶段 5）。
- WHEA/内存 → 硬件科：`mdsched`、拔条交叉、M.2 散热；软件面无法根治的如实说。
- 微码类反复 0x101/0x12B 现场（13/14 代酷睿）→ pc-care B 线 BIOS 微码。

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| Minidump 目录是空的 | 没配 dump / 盘满写不进 | 先看 CrashControl 与 C 盘水位（转 windows-storage） |
| 1001 的模块是 ntoskrnl | 真凶已卸装，模块名丢了 | 按参数与时间线找"案发时装了什么" |
| 每次蓝屏码不同 | 内存/供电类硬件特征 | 别逐个码找驱动，直接硬件科 |
| 更新后才崩 | WU 偷推驱动 | 查 `Get-WindowsDriver -Online -All` 日期；组策略锁设备ID（pc-care） |
