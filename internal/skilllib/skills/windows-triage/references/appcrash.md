# 程序崩溃与"未响应"取证（C 线细则）

核心：崩溃归因看**出错模块**；"未响应"是另一类病（挂起），别混着治。

## 取证命令（只读）

```powershell
# 崩溃三要素：进程 / 出错模块+版本 / 异常码
Get-WinEvent -FilterHashtable @{LogName='Application'; Level=2; ProviderName='Application Error',' .NET Runtime','Windows Error Reporting'} -MaxEvents 30 -EA SilentlyContinue |
  Select TimeCreated,ProviderName,Message | Format-List
# WER 报告档（含堆栈摘要，比事件更全）
Get-ChildItem "$env:LOCALAPPDATA\Microsoft\Windows\WER\ReportArchive","$env:LOCALAPPDATA\Microsoft\Windows\WER\ReportQueue" -Directory -EA SilentlyContinue |
  Sort LastWriteTime -Desc | Select -First 10 Name,LastWriteTime
# 崩溃转储（若开了 LocalDumps）
Get-ChildItem "$env:LOCALAPPDATA\Crashes","D:\dumps" -Filter *.dmp -EA SilentlyContinue | Sort LastWriteTime -Desc | Select -First 5
```

## 出错模块分科表

| 出错模块 | 判读 | 处置方向 |
|---|---|---|
| 应用自己的 dll/exe | 应用缺陷 | 查版本 changelog / 回退 / 报厂商 |
| ntdll / ucrtbase / ntdll+heap | **堆破坏**，真凶是往别人堆里写东西的第三方 DLL | 找注入方：杀软、覆盖层(Steam/游戏加加)、美化(StartAllX/ExplorerPatcher)、输入法、录屏 |
| nvlddmkm / atidxx64 / nvwgf2umx | 显卡驱动/显存 | 驱动回滚或换稳定版（pc-care A 线）；伴随花屏=硬件嫌疑 |
| clr / coreclr | .NET 异常（多为应用自身） | 看 .NET Runtime 事件的托管堆栈 |
| stackoverflow 类（无模块+0xC00000FD） | 递归失控 | 应用缺陷或插件冲突，干净启动对照 |

## 第三方注入定位（堆破坏的正路）

```powershell
# 该进程加载的非系统 DLL（复现时跑；或用任务管理器→详细信息→加"模块"列）
$p = Start-Process <程序> -PassThru; Start-Sleep 5
$p.Modules | Where-Object { $_.FileName -notmatch 'Windows|System32|SysWOW64' } | Select ModuleName,FileName
```
对照表：`LFF*.dll`=Logitech、`RTSSHooks`=RTSS/MSI AB、`sppc` 类美化、杀软自家 dll——**卸载/禁用注入方后复测才算归因闭环**。

## "未响应"（1002 挂起）取证

```powershell
Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='Application Hang'} -MaxEvents 10 -EA SilentlyContinue | Select TimeCreated,Message
```
- 偶发一次+磁盘红灯 → 先走 windows-storage（页面文件/磁盘满会把所有程序拖成"未响应"）。
- 反复同一程序 → 开挂起转储再抓现行：
  ```powershell
  # LocalDumps：崩溃+挂起都留 dump（变更，先报确认）
  New-Item "HKLM:\SOFTWARE\Microsoft\Windows\Windows Error Reporting\LocalDumps\<程序>.exe" -Force | Out-Null
  Set-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\Windows Error Reporting\LocalDumps\<程序>.exe" DumpFolder -Value "D:\dumps" -Type ExpandString
  Set-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\Windows Error Reporting\LocalDumps\<程序>.exe" DumpType -Value 2 -Type DWord
  ```

## 干净启动对照（归因二分法）

`msconfig` 服务页 → 隐藏所有 Microsoft 服务 → 全部禁用 + 任务管理器启动项全关 → 重启复测。
好了=第三方圈定，再半分组启用二分到凶手；没好=系统/硬件面，转 A/B 线。**别拿"禁用一切"当处方，它只是对照实验。**

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| 事件里模块是 unknown | 加载即崩，模块名都来不及填 | 看异常码+时间线找"新装了什么" |
| WER 弹窗被"关闭报告"策略禁了 | 现场丢失 | 查 `HKLM\...\WER` 的 Disabled；恢复默认属变更 |
| 只有管理员能看到全部事件 | UAC 过滤 | 取证用提权 shell，如实说明 |
| 崩溃伴随 Windows Error Reporting 1001 但无 dump | 盘满写不进 | 转 windows-storage，空间病伪装成崩溃病 |
