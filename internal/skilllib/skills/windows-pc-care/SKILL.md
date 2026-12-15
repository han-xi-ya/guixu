---
name: windows-pc-care
requires-mcp: true
description: Windows 电脑养护四合一——驱动体检升级、BIOS 更新、可优化项盘点、把桌面/下载/文档等用户目录迁出 C 盘。当用户说"检查/更新驱动""升 BIOS""电脑卡顿想优化""看看有什么可优化项""C盘满了腾地方""把桌面/下载/文档挪到X盘""给电脑做一次体检/养护"时使用。不适用于：归墟等应用代码改动、纯软件安装卸载（走归墟自己的软件管理）。
---

# Windows 电脑养护（驱动 / BIOS / 优化 / 目录迁移）

一次完整养护 = 阶段 0 摸底 → 按诉求走 A/B/C/D 四条能力线（可只走其一）。
总纪律：**先取证再动手；一次只改一个变量；官方"有得下"≠"该你装"；动 boot-start 驱动和 BIOS 前先给用户风险确认。**

## 硬性前置（每条能力线都要过）

1. **机器身份**：先调归墟 MCP `guixu_sysinfo`（`mode:"full"`，只读、不联网）：整机型号 / BIOS 版本 / OS 构建 / CPU / 内存水位 / 显卡驱动 / 磁盘卷 / 网络接口一次拿齐。档案管不到的面（故障设备、逐设备驱动版本、用户目录位置、电源/页面文件、BitLocker/WinRE）用下面这段只读 PowerShell 补齐——**两半都齐才算摸底完成**：

   ```powershell
   # 故障设备 + 问题码（28=缺驱动即"未知设备"，10=无法启动，22=被禁用）
   Get-PnpDevice | Where-Object Status -ne OK | ForEach-Object {
     $pc = (Get-PnpDeviceProperty -InstanceId $_.InstanceId -KeyName "DEVPKEY_Device_ProblemCode").Data
     "{0} 码={1} {2} {3}" -f $_.Status,$pc,$_.FriendlyName,$_.InstanceId }
   # 关键驱动版本（DEVPKEY 口径，按类别抽样；全量细则见 references/drivers.md 阶段 1）
   foreach ($cls in @("Display","Net","Bluetooth","Media","System","DiskDrive","USB")) {
     Get-PnpDevice -Class $cls -Status OK -EA SilentlyContinue | Where-Object { $_.InstanceId -notmatch "ROOT\\" } |
       Select-Object -First 6 | ForEach-Object {
         $v = (Get-PnpDeviceProperty -InstanceId $_.InstanceId -KeyName "DEVPKEY_Device_DriverVersion" -EA SilentlyContinue).Data
         $d = (Get-PnpDeviceProperty -InstanceId $_.InstanceId -KeyName "DEVPKEY_Device_DriverDate" -EA SilentlyContinue).Data
         if ($v) { "[{0}] {1}  v{2}  {3}" -f $cls, $_.FriendlyName, $v, $d } } }
   # 用户目录当前位置（D 线基线）+ OneDrive 接管预警
   Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders" |
     Select-Object Desktop,Personal,"My Pictures","My Music","My Video","{374DE290-123F-4565-9164-39C4925E467B}"
   Test-Path "$env:USERPROFILE\OneDrive"   # True → 走 D 线前先查 KFM 接管状态
   # 电源 / 休眠 / 页面文件（C 线输入）
   powercfg /getactivescheme
   (Get-Item "$env:SystemDrive\hiberfil.sys" -Force -EA SilentlyContinue).Length
   Get-CimInstance Win32_PageFileUsage -EA SilentlyContinue | Select-Object Name,CurrentUsage
   # BitLocker / WinRE（A/B 线变更前必过的两道闸；manage-bde 需管理员才有输出）
   manage-bde -status
   reagentc /info
   ```

   客户端未挂归墟 MCP 或调用失败 → 机器身份回落 `Get-CimInstance Win32_BaseBoard/Win32_BIOS/Win32_Processor/Win32_OperatingSystem` + `Get-Volume`/`Get-PhysicalDisk`，其余不变。后续一切判断以摸底结果为准。
2. **动手授权**：只读盘点可直接做；升级驱动、刷 BIOS、迁目录、改服务/策略属变更，逐条列出"改什么、为什么、可回滚吗"，用户确认后才执行。
3. **电源与重启窗口**：笔记本必须 AC 供电且电量 ≥30%；涉及 BIOS/存储驱动时确认用户接受一次重启。
4. **BitLocker**：`manage-bde -status`。已加密时——刷 BIOS 或装厂商固件**前**必须 `manage-bde -protectors -disable C:`（挂起），完成后自动恢复；不挂起会触发重启要恢复密钥，且 WU 固件通道在独显机上有直接失败的已知问题。无恢复密钥备份时**禁止**继续。
5. **还原点**：变更前 `Checkpoint-Computer`；确认 WinRE 可用（`reagentc /info`），WinRE 缺失 + 无 PE 盘则 boot-start 类变更一律放弃。

## A 线 · 驱动体检与升级 → references/drivers.md

盘点(问题码/硬件ID) → 官网抓最新包(直链在页面内嵌 JSON) → **适用性核验**(包内 INF 设备 ID 与本机有交集才装) → 风险从低到高排序 → `pnputil /add-driver x.inf /install` → 用 `DEVPKEY_Device_DriverVersion` 验证。
铁律浓缩：静默只认 pnputil；绝不为"修复"禁用设备；VMD/RST/RAID 等 boot-start 存储驱动装前必查"已知坏版本"。

## B 线 · BIOS 更新 → references/bios.md

三条通道按稳妥度排序：**UEFI 内闪（EZ Flash 类，首选）> 厂商 Windows 工具（fwupd/Dell/HP/Lenovo）> WU 固件推送（被动）**。
流程：查当前版本与官网 changelog → 判断"该不该升"（安全修复/微码/硬件兼容才升，纯版本号追新不升）→ 挂 BitLocker → 记录现有 BIOS 设置（XMP/启动顺序）→ 刷 → 复验 `Win32_BIOS.SMBIOSBIOSVersion` → 重设选项 → 恢复 BitLocker。
案例锚点：13/14 代酷睿"空闲整机僵死、零日志"多对应微码 0x12B/0x12F，BIOS 升微码可根治——驱动治不了的卡先想到 BIOS。

## C 线 · 可优化项盘点 → references/optimize.md

只读采集 12 组数据（启动项/服务/计划任务/电源/存储/虚拟内存/休眠/索引/游戏覆盖/遥测/更新策略/盘用量），输出一张 **该做 / 可选 / 不该动** 三档表，附每项的磁盘或性能收益估算。用户勾选后才执行，执行序按"零风险→低风险"。
卡顿类诉求先走 drivers.md 的取证法（看门狗 + logman 按秒对齐），别直接开优化。

## D 线 · 用户目录迁出 C 盘 → references/move-user-folders.md

默认推荐迁移集：**Desktop、Downloads、Documents、Videos、Music、Pictures**（桌面若已被应用/脚本当工作目录，先提醒路径硬编码风险）。目标盘要求：NTFS、非可移动、剩余空间 ≥ 当前数据 2 倍。
正路是资源管理器"属性→位置→移动"；位置页缺失或被 OneDrive 占用时按 references 的顺序处理（先解 KFM 同步再迁），注册表直改是最后手段且必须注销重登复验。

## 收尾（任何能力线都要）

- 变更逐条给"操作 / 前后值 / 回滚方法"清单。
- 卡顿疗效用 GAP 计数或响应样本前后对比，样本不够长不下结论。
- 新踩的坑回写本机已安装技能目录对应 references 的"避坑"节；机上有归墟源码仓时同步改内置库 `internal/skilllib/skills/windows-pc-care/`，否则下次安装又把旧坑发回来。

## 避坑速查（跨线通用）

| 现象 | 原因 | 正确做法 |
|---|---|---|
| pnputil 装完仍显示旧版 | WMI 枚举缓存 | 只认 `DEVPKEY_Device_DriverVersion` |
| 刷 BIOS 后重启索要恢复密钥 | TPM PCR 变化 | 刷前挂起 BitLocker |
| 迁移报"不能将一个文件夹映射为另一个子文件夹" | 新旧 known folder 互为父子 | 目标目录不得嵌套于其他个人文件夹 |
| OneDrive 机器上"位置"页消失 | KFM 接管了该文件夹 | 先在 OneDrive 停止"重要文件夹备份" |
| 禁用设备想"重置" | WMI/DWM 枚举超时放大卡顿 | 记状态动完立即恢复 |
| `setup.exe -s` 静默失败 | InstallShield 提权后工作目录变 system32 | 一律 pnputil + 绝对路径 |
