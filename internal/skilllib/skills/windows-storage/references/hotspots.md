# 热点清单（阶段 1→2 对照表）

每项：**查（只读）→ 清（按档）→ 备注**。收益量级按常见机器给参考值，实际以查出的数为准——逐条给证据数值，不给"据说"。

## 系统类

| 热点 | 查 | 清 | 档/备注 |
|---|---|---|---|
| 用户+系统 Temp | `(Get-ChildItem $env:TEMP -Recurse -File -EA SilentlyContinue | Measure Length -Sum).Sum/1MB` | `Remove-Item "$env:TEMP\*" -Recurse -Force -EA SilentlyContinue`（占用中的自然跳过） | 零风险；关着的大软件先关再清 |
| 系统 Temp | `C:\Windows\Temp` 同法 | 同法（提权） | 零风险 |
| WER 崩溃报告 | `$env:LOCALAPPDATA\Microsoft\Windows\WER\ReportArchive` | 直接清 | 零风险；triage 正在取证的别动 |
| 蓝屏 dump | `C:\Windows\Minidump`、`MEMORY.DUMP` | 老档清掉，留最近一枚 | 零风险；急诊进行中=物证 |
| 交付优化缓存 | `Get-DeliveryOptimizationSize` | `Delete-ServiceData -ServiceName DoSvc -RetentionState 0` 或设置里清 | 零风险 |
| WU 下载缓存 | `C:\Windows\SoftwareDistribution\Download` | 停服务再清：`Stop-Service wuauserv; Remove-Item ...\Download\* -Recurse -Force; Start-Service wuauserv` | 零风险；正在下更新的时段别动 |
| 回收站 | `(New-Object -ComObject Shell.Application).Namespace(0xA).Items().Count` | `Clear-RecycleBin -DriveLetter C -Force` | 零风险；先让用户确认没要捡的文件 |
| WinSxS 组件存储 | `Dism /Online /Cleanup-Image /AnalyzeComponentStore`（Reclaimable 列=可回收量） | `Dism /Online /Cleanup-Image /StartComponentCleanup`；狠一点加 `/ResetBase` | 需确认：ResetBase 后已装累积更新不可卸，更新稳定 ≥1 周再做 |
| 影子副本 | `vssadmin list shadowstorage` | 上限收缩：`vssadmin resize shadowstorage /for=C: /on=C: /maxsize=5%`（示例） | 需确认：还原点历史会缩 |
| hiberfil.sys | `(Get-Item C:\hiberfil.sys -Force).Length` | 不用休眠：`powercfg /h off`；留快速启动改 reduced：`powercfg /h /type reduced` | 需确认：off 会连快速启动一起关 |
| 页面文件 | `Get-CimInstance Win32_PageFileUsage` | 挪非系统盘/固定大小：系统属性→高级→性能设置→高级→虚拟内存 | 需确认：≥16G 内存机才谈缩小；蓝屏取证依赖它 |
| 索引 | `Get-Service WSearch; $env:PROGRAMDATA\Microsoft\Search\Data` | 收范围（索引选项里改），不关服务 | 需确认：全盘索引在机械盘上是卡顿源 |
| 缩略图/图标缓存 | `%LOCALAPPDATA%\Microsoft\Windows\Explorer\thumbcache_*` | 关 explorer 后清，自动重建 | 零风险；首次翻图目录会慢 |
| 预读 | `C:\Windows\Prefetch` | 可不清（常态 <50MB） | SSD 上清了无收益 |

## 开发工具类（开发机大头）

| 热点 | 查 | 清 | 备注 |
|---|---|---|---|
| npm | `npm cache verify`（报体量） | `npm cache clean --force` | 低风险，下次装包重下 |
| pnpm | `pnpm store path` 目录量 | `pnpm store prune` | 低风险 |
| pip | `pip cache dir` 量 | `pip cache purge` | 低风险 |
| conda | `conda clean -a -n`（干跑看量） | `conda clean -a -y` | 低风险；envs 本体别动 |
| Go | `go env GOCACHE GOMODCACHE` 量 | `go clean -cache -modcache`（modcache 全清=下次全重下，慎用） | 低风险；分网络差的机器只清 cache |
| NuGet | `%USERPROFILE%\.nuget\packages` 量 | `dotnet nuget locals all --list` 看位置，`--clear` 清 | 低风险 |
| Gradle/Maven | `.gradle\caches`、`.m2\repository` | 按项目活跃度清旧缓存 | 低风险；大仓重同步耗流量 |
| Docker | `docker system df` | `docker system prune -a --volumes`（volumes 会问） | 需确认：prune --volumes 删数据卷！逐条让用户勾 |
| WSL | 见 wsl-docker.md | 同左 | vhdx 只增不减，必须显式压缩 |
| IDE | JetBrains `%LOCALAPPDATA%\JetBrains`、VS Code `%APPDATA%\Code\User\workspaceStorage` | 只清旧版本号目录与废弃 workspace 缓存 | 低风险；认版本再删 |
| 包管理器安装器缓存 | `C:\ProgramData\Package Cache`（VC 运行库等） | **别删** | 删了修复/卸载会炸 |

## 应用类

| 热点 | 查 | 清 | 备注 |
|---|---|---|---|
| 聊天工具（微信/QQ/钉钉） | 各自存储目录（微信默认 `%USERPROFILE%\Documents\WeChat Files`） | **改存储路径到数据盘**（应用内设置），别硬删聊天记录 | 大头；治源头 |
| 浏览器缓存 | Chrome/Edge `%LOCALAPPDATA%\...\User Data\Default\Cache` | 应用内清缓存，或关浏览器清 Cache 目录 | 零风险；登录态在别处不受影响 |
| 下载器默认目录 | `Downloads` 体量 | 转 pc-care D 线迁移，或归档删除 | 用户数据，只列不动 |
| OneDrive | `%USERPROFILE%\OneDrive` 占本地量 | 设置"按需文件"释放本地 | 需确认：文件留云端 |
| 游戏库 | Steam `steamapps` 各游戏体量 | 平台内卸载，不手删 | 用户选择 |
| 休眠唤醒日志/转储 | `C:\Windows\System32\logwifiscan*.etl`、`*.etl` 散落 | 老 etl 可清 | 零风险 |

## 通用挪移手段（清无可清时）

- **单目录挪盘+junction**：`robocopy <src> <dst> /E /MOVE` 后 `mklink /J <src> <dst>`——应用硬编码路径时的正路（pc-care D 线避坑表同款纪律：先 robocopy 完成再建链）。
- **NTFS 压缩**：只读归档类目录 `compact /c /s /i <目录>`；程序目录、日志热写目录别压。
- **存储感知**：`ms-settings:storage` 开自动 Temp/回收站治理，长期免维护。
