# 驱动体检与升级（A 线细则）

核心纪律：先取证再动手，一次只改一个变量，官方"列出可下载"不等于"推荐安装"。

## 铁律

1. **验证版本只认 `DEVPKEY_Device_DriverVersion`**，不要信 `Win32_PnPSignedDriver`/`Get-CimInstance` 的 `DriverVersion`——有枚举缓存，装完仍显示旧版会误判"没装上"。
   ```powershell
   $d = Get-CimInstance Win32_PnPEntity | Where-Object { $_.Name -match "<设备名>" } | Select-Object -First 1
   (Get-PnpDeviceProperty -InstanceId $d.DeviceID -KeyName "DEVPKEY_Device_DriverVersion").Data
   ```
2. **静默安装只用 `pnputil /add-driver <绝对路径>\x.inf /install`**。别调厂商 `AsusSetup.exe`/`setup.exe -s`（InstallShield 静默参数常退码 1，提权后工作目录被重置到 system32，相对路径全失效）。
3. **绝不为"修复"去设备管理器禁用设备**：禁用 PnP 设备会让 WMI/DWM 反复枚举超时，实测把微卡放大成 17–60 秒长冻结。要动先记状态，动完立即恢复。
4. **boot-start 存储驱动（VMD/RST/RAID/HBA）装前必查"已知坏版本"**：搜 `Intel Community <版本号> broke boot` / `<版本号> BSOD 0x139`。案例：Intel RST VMD 20.2.6.1025 在多台 ASUS+VMD 机器重启即 `KERNEL_SECURITY_CHECK_FAILURE 0x139`，WinRE/安装器/Diskpart 全看不到 NVMe，且 WU 会自动重推。确认坏版就保持旧版，用组策略"设备安装限制"锁硬件 ID 防 WU 偷推（可逆）。
5. **PowerShell 内联脚本忌全角引号、忌 `&`/`{}` 裸传**：复杂逻辑写 `.ps1` 再 `-File`；含 `&` 的硬件 ID 放变量。
6. **别并发装**：驱动安装栈有全局锁，pnputil/setup 并发互踩。

## 阶段 1 · 盘点

显卡当前驱动版本/日期可先从归墟 MCP `guixu_sysinfo`（`mode:"full"`）的 gpus 段直读（注册表驱动源口径），省一轮枚举；全量故障设备与逐类驱动版本仍按下表跑：

```powershell
# 故障设备 + 问题码（28=缺驱动即"未知设备"，10=无法启动，22=被禁用）
Get-PnpDevice | Where-Object Status -ne OK | ForEach-Object {
  $pc = (Get-PnpDeviceProperty -InstanceId $_.InstanceId -KeyName "DEVPKEY_Device_ProblemCode").Data
  "{0} 码={1} {2} {3}" -f $_.Status,$pc,$_.FriendlyName,$_.InstanceId }
# 全量当前版本
Get-CimInstance Win32_PnPSignedDriver | Where DriverVersion | Sort DeviceName -Unique |
  Select DeviceName,DeviceClass,DriverVersion,DriverDate,INFName
# 未知设备的硬件 ID（决定下哪个包）：CC_0C80=Serial IO I3C/I2C，CC_0C05=SMBus，ACPI\INTC1085=GPIO → 归 Chipset/SerialIO 包
(Get-PnpDeviceProperty -InstanceId "<InstanceId>" -KeyName "DEVPKEY_Device_HardwareIds").Data
```

## 阶段 2 · 查制造商官方最新版

厂商支持页多为 JS 渲染，**直链藏在页面内嵌 JSON**：
```bash
curl -sL -A "Mozilla/5.0" "<厂商驱动页>" -o drv.html
grep -oE '/pub/ASUS/[^"]+\.zip' drv.html | sort -u   # 华硕示例；文件名自带发布日期 _YYYYMMDD
```
- 按类别目录（03CHIPSET/05SATA/…）取发布日期最大者。
- CDN 路径大小写敏感（`/pub/ASUS/MB/` 大写 MB 才 200）。验证直链：`curl -sIL <url> | grep -i content-length`。
- 官方 SHA256 逐条比对下载产物；老条目无 SHA 时靠来源域名+文件名核验。
- 整机品牌机（Dell/HP/Lenovo）优先用官方序列号查询页或厂商更新工具，别用主板页。

## 阶段 3 · 适用性核验（省得装空包）

下载解包后，**先 grep 包内 INF 是否认领本机硬件 ID**：
```bash
grep -aoiE "VEN_8086&DEV_[0-9A-F]{4}|ACPI\\\\[A-Z0-9]+" "<包>/**/*.inf" | sort -u
```
有交集才装。常见陷阱：DTT/IPF（动态调优/创新平台框架）是移动/ATP 产物，包内 ID 全对不上桌面平台——装了空转。

## 阶段 4 · 风险分级与顺序

先实测本机连接依赖再排序（上网走哪条链路，也可从 `guixu_sysinfo` 的 network 段先看活动接口，细节仍以下表为准）：
```powershell
Get-NetConnectionProfile; Get-NetIPInterface -ConnectionState Connected -AddressFamily IPv4  # 上网走有线还是WiFi
Get-PnpDevice -Class Bluetooth -Status OK                                                     # BT有无已连接设备
Get-CimInstance Win32_PnPEntity | Where { $_.Name -match "Mouse|Keyboard" } | Select DeviceID # BTH=蓝牙键鼠,动BT会断输入
```
| 档 | 类别 | 风险点 |
|---|---|---|
| 低 | 蓝牙(无连接)、WiFi(走有线) | 几乎无 |
| 中低 | 音频 | 影响声音输出 |
| 中 | 有线网卡(在用) | 更新重启网卡几秒断网；本地工具不受影响 |
| 中高 | MEI | 固件通信接口 |
| **最高** | **VMD/RST/RAID 存储驱动** | boot-start，装错=重启进不去系统 |

顺序：先测仪器基线 → 低档逐个装每步验证 → 高档最后。

## 阶段 5 · boot-start 安全网（装前全套）

```powershell
Checkpoint-Computer -Description "升级 VMD 前" -RestorePointType MODIFY_SETTINGS
Copy-Item C:\Windows\System32\drivers\iaStorVD.sys "<备份目录>\iaStorVD.sys.<旧版本>" -Force
pnputil /enum-drivers | Select-String "iastorvd" -Context 3    # 找旧 oemN.inf 作回滚料
reagentc /info                                                  # Disabled且无恢复分区=砖机难救，据此放弃升级
(Get-ItemProperty "HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate").ExcludeWUDriversInQualityUpdate
(New-Object -ComObject Microsoft.Update.Session).CreateUpdateSearcher().Search("IsInstalled=0 and Type='Driver'").Updates | Select Title
```
WinRE 缺失 + 无 PE 盘 → **不要赌 boot-start 驱动**。

## 阶段 6 · 执行与验证

```powershell
Start-Process cmd.exe -Verb RunAs -Wait -PassThru `
  -WorkingDirectory "<inf目录>" `
  -ArgumentList "/c pnputil /add-driver <x>.inf /install > <日志绝对路径>"
```
- pnputil 对"已正常工作的同型号旧驱动"可能只入库不热替换；芯片组类（System 设备）常要重启才生效。
- 每装一个：DEVPKEY 验版本 + 该设备 `Status=OK 码=0` + 网络类跑 `Test-NetConnection <网关>:53`（ICMP 常被路由器禁，别用 ping 判连通）。

## 阶段 7 · "卡"起因的取证法

驱动只是嫌疑之一。双仪器按秒对齐，别猜：
- **看门狗**：`Start-Sleep 200ms` 循环记 `Get-Date`，相邻差 >1.5s 记 GAP，只在停顿时写一行。它也被冻=全局 stall；它正常别的卡=局部。
- **logman**：服务级 1 秒采样写盘（`typeperf` 缓冲写会丢数据，禁用）。采 Processor Queue Length / Context Switches/sec / % Privileged Time。
- **判据形状**：冻结时就绪队列几百 + priv%≈0 + ctx/s 从 2 万崩到 1 千 → 时间被 OS 之下层偷走（SMI 风暴/hypervisor 饿死根分区），系统日志零记录是其特征；磁盘卡死不是这形状（线程进"等待"态不进就绪队列）。
- 排除法实测项：鼠标抖动（低级钩子测报告间隔，125Hz 齐=非输入侧）、GPU/TDR、WHEA、睡眠唤醒、设备省电。
- 若形状指向微码/固件 → 转 B 线（BIOS）。
