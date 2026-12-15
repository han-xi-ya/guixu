# BIOS 更新（B 线细则）

## 该不该升（先判断再动手）

升的正当理由（任一即可）：
- **安全通告**（厂商 advisories、CVE 编号，企业环境尤其）
- **CPU 微码修复**——13/14 代酷睿"空闲/轻负载整机僵死、零日志"对应华硕 1805 微码问题，1806/1836 系（0x12B/0x12F）修 Vmin Shift。这类卡顿驱动和系统优化都治不了，唯一解是刷 BIOS。
- **硬件兼容**（新内存条点不亮、新 GPU 识别异常）
- 设备管理器/厂商工具明确提示固件待更新（fwupd `Get-Devices` 有 pending）

不升的理由：纯版本号追新、当前版本已在 changelog 被标注回退/撤回（known issue）、笔记本 BIOS 更新要求持续供电但拿不到 AC。

## 通道选择（稳妥度降序）

1. **UEFI 内置闪（EZ Flash / Instant Flash / M-Flash / Q-Flash）**——最可控：不进 OS、不会被 WU/杀软干扰。做法：官网下 CAP/CAPSULE 或按厂商要求重命名（华硕主板常需改 `.CAP`；部分品牌机要 BIOS 内 USB 直读原文件名），FAT32 U 盘根目录，开机进固件菜单刷。
2. **厂商 Windows 工具 / fwupd**——Dell（BIOS via Windows Update、Dell Command|Update）、HP（Image Assistant）、Lenovo（Vantage `systemupdate`、`lenovo-firmware` 走 fwupd）、华硕主板无官方 Windows 闪退渠道（用 1）。`fwupdmgr get-devices --show-unsupported` 看有没有 pending 固件。
3. **WU 固件推送**——被动等，且独显+BitLocker 绑定 PCR 的机器有已知失败案例（Dell KB），不作为主动手段。

## 刷前检查单（逐项过）

当前 BIOS 版本串可从归墟 MCP `guixu_sysinfo` 的 machine 段（`biosVersion`）直读；发布日期与厂商明细不在档案里，仍需 Win32_BIOS：
```powershell
Get-CimInstance Win32_BIOS | Select SMBIOSBIOSVersion,ReleaseDate,Manufacturer   # 当前版本
manage-bde -status          # BitLocker：已加密 → manage-bde -protectors -disable C:（挂起）；先确认恢复密钥有备份，没有就停
```
- 笔记本：AC 供电 + 电量 ≥30%；台式机：确认不会碰 UPS/跳闸时段。
- **导出/截图记录现有 CMOS 设置**：XMP/EXPO、启动顺序、Above-4G/Resizable BAR、ERP、C-State、虚拟化开关——刷完全部回默认，漏设 XMP 会出现"升完变慢"假象。
- 超频/CPU 降压用户：BIOS 更新清空 PBO/降压曲线，先记录。
- 双 BIOS 板（BIOS FlashBack）：确认闪哪个、主备关系。

## 执行

- UEFI 闪：断电插稳 U 盘 → 进 Flash 向导 → 选文件 → 确认 diff 版本 → 让它跑完，中途断电=砖（FlashBack 可救的机型除外）。
- 厂商工具：按工具自己的重启流程走，别中途点跳过。

## 刷后验证

1. 进系统 `Win32_BIOS.SMBIOSBIOSVersion` 与目标一致（也可 `guixu_sysinfo` 复核 machine 段——档案现采快照，不落旧数据）。
2. 恢复 BitLocker：挂起会在 2 次重启或 14 天后自动回护，手动确认 `manage-bde -status`  Protection=On。
3. 重进 CMOS 恢复记录过的设置（XMP、启动顺序、Above-4G）。
4. 若是为修卡顿而刷：重架看门狗/logman 跑 ≥2 个使用时段，用 GAP 计数前后对比作疗效判据。
5. Windows 首次重启后后台在重建索引/预编译，头半小时的卡不算回归。

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| 刷后开机索要 BitLocker 恢复密钥 | PCR 变化未挂起 | 预防：刷前 disable protectors；补救：从 Azure AD/微软账户/打印件取密钥 |
| 刷后内存频率掉回 JEDEC | CMOS 复位 | 重开 XMP/EXPO |
| WU 反复推同一固件失败 | 独显机 PCR 绑定已知问题 | 改走厂商工具或 UEFI 闪 |
| 官网只有新版、想回退 | BIOS 一般不支持降级（防微码回滚漏洞） | 双 BIOS/FlashBack 机型才可回；先查 changelog 再刷 |
