# 开机慢与休眠唤醒异常（D 线细则）

## 开机慢：先量，再治

```powershell
# 开机总耗时：EventLog 100 = "启动完成"事件（含毫秒值）
Get-WinEvent -LogName 'Microsoft-Windows-Diagnostics-Performance/Operational' -EA SilentlyContinue |
  Where-Object Id -in 100,101,102,103,106,109,110 | Select -First 20 TimeCreated,Id,LevelDisplayName,Message | Format-List
# 事件 100 正文直接给"启动持续时间(ms)"；101=关机耗时，103=快速启动休眠恢复
```
判读：
- 100 事件 <60s 且 SSD：用户体感的"慢"多半在**进桌面后的自启软件**，不在内核启动——转启动项面（windows-pc-care C 线启动负担）。
- >90s 或机械盘：查磁盘健康与页面文件（windows-storage）。
- 只有更新日慢：正常，更新后台在干活，别为此"优化"。

**诊断前置：关快速启动。** 快速启动=半休眠内核，会把"装驱动后必现"的问题稀释成玄学；复现测试期一律 `powercfg /h off` 临时关休眠面（属变更，测完恢复，先报确认）。

## 睡不进去 / 秒醒

```powershell
powercfg /requests                    # 谁持着睡眠锁（驱动/进程/电源请求）
powercfg /devicequery wake_armed      # 哪些设备有权唤醒机器
powercfg /lastwake                    # 上一次唤醒的元凶
powercfg /waketimers                  # 计划唤醒（更新/备份任务）
```
- 鼠标键盘微抖醒：`Get-PnpDevice -Class Mouse,Keyboard` 找设备→属性→电源管理取消"允许计算机关闭此设备以节约电源"反向的唤醒位（或拔无线接收器对照）。
- `powercfg /requests` 出现某网卡驱动长期持锁：驱动科，转 pc-care A 线。
- WMI 激活的 waketimer：多为更新/维护计划，`Get-ScheduledTask | Where Settings.WakeToRun` 点名。

## 现代待机（S0）机器：包里发烫 / 掉电快

S0 低电量待机≈"假装睡着"，固件/驱动没进 DRAM self-refresh 就是真耗电。定案靠报告：
```powershell
powercfg /sleepstudy /output "$env:TEMP\ss.html"; Start-Process "$env:TEMP\ss.html"
# 看 Resiliency Periods 图：绿色=真睡，黄色/红色=待机泄漏段；对照段内活动堆栈
powercfg /batteryreport /output "$env:TEMP\batt.html"; Start-Process "$env:TEMP\batt.html"
```
- 红/黄段集中且伴随耗电：常见凶手=蓝牙外设轮询、网卡 Modern Standby 驱动缺陷、某 App 的后台活动——按段内列出的设备/进程逐个排除（变更类处置先报确认）。
- 电池报告设计容量/满充容量比 <80%：物理衰减，软件无解，如实说换电池。
- BIOS 有 S0 vs S3(Windows 10/11 待机) 选项的机器：想彻底告别现代待机可切 S3（属 BIOS 变更，回滚=切回，先报确认）。

## 关不了机 / 关机卡"正在关机"

- 经典凶手：挂起的网络盘/打印机句柄、杀软过滤驱动、`Explorer` 无响应。取证顺序：事件 101 有没有写进去（写进去=系统侧正常，卡在用户态）→ 干净启动对照（appcrash.md 的二分法同款）。
- 混合睡眠+页面文件被挪走会互相打架：虚拟内存恢复"系统管理"对照一次（变更，先报）。

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| "开机 3 分钟"但事件 100 只有 25s | 慢在自启软件与网盘同步 | 治启动项，别动系统 |
| 诊断期没关快速启动 | 半休眠掩盖冷启动问题 | 先关再测，测完恢复 |
| sleepstudy 里没有睡眠段 | 机器根本没睡（requests 持锁） | 先 /requests 再读报告 |
| 拔了网线才能睡 | 网卡驱动待机缺陷 | 驱动回滚/更新（pc-care A 线），不是设置玄学 |
