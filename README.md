# 归墟 guixu

<p align="center">
  <img src="assets/logo-128.png" width="128" alt="归墟 logo：百川归峡">
</p>

> 归墟者，百川之所归。——《列子·汤问》

**单个 exe 的 Windows 工具箱**：便携软件托管引擎 + 桌面 / 开发 / 网络 / 系统实用模块。
Go + [Viva](https://github.com/vivaui/viva) 原生 GPU 渲染——无 WebView、无前端工具链、无安装器、零运行时依赖。

- **下载即跑**：解压运行 `guixu.exe`，数据默认落在 exe 同级的 `guixudata\`，可在设置里改绑任意目录；拷走整个目录就是完整搬家。
- **托管引擎**：从上游取数 → 官方摘要逐字节校验 → 解包落位 → 记账。多版本并存、认定生效、一键升级、旧版清理、账本可导出导入。
- **只装带官方摘要的发布**：字节数或 SHA-256 不符就不落位，不猜、不凑、不跳过。

## 界面

左侧六组 + 设置，共用顶部搜索（`Ctrl+K` 任意页面直达）：

| 页面 | 内容 |
|---|---|
| **工作台** | 托管软件状态总览 + 模块目录；「一键检测更新」逐项比对全部已托管家（只比版本，不安装） |
| **桌面影音** | 快捷轮盘、任务栏透明（内置）、AirSnip 轻截、sniplite 截图贴图、Keyviz、MarkerOn、QuickLook、Arke 文件管理器、Bili23 Downloader、果核看图、PicLite |
| **开发工具** | DBX、Motty、CC Switch、GoNavi、OpenIDEA、Paseo、环境检查、AI 命令行、内置终端、JSON 格式化、二维码生成 |
| **投屏互联** | escrcpy（安卓）、iPhoneMirror、ZenLink、Piik 屏幕分享、CrossDesk |
| **网络工具** | FlClash、frpc 穿透（项目化）、测网速、局域网设备发现、公网 IP、WLAN 已存网络、端口扫描、端口查杀、局域网快传、微信 ClawBot |
| **系统工具** | Argus 任务管理器、BC 卸载、HEU KMS、Rufus、MangoDisk、WSL 管理、NanaZip / EarTrumpet 包页 |
| **设置** | 开机与退出（含**归墟本体桌面快捷方式**）、通知与日志、强杀确认、外观主题（三档配色 + 色板 + 界面字体）、存储目录树、关于与更新 |

**Windows 系统工具快捷入口**：在快捷轮盘选槽位或分组，或在「设置 → 托盘菜单」点「添加应用或系统工具」，从「Windows 系统工具」选取。七项工具与「设置 → 系统管理」一致，点击直接打开 Windows 界面，不恢复归墟窗口。首次启动的轮盘默认内置「网络工具」「系统工具」「开发日常」「图片视频」四组，七项系统工具和「打开归墟」都收在「系统工具」组里；「打开归墟」点一下直接恢复主窗口，不用先点托盘。四组都可在设置页继续增删调整。

**开发工具 → AI 命令行**：独立页面默认打开 Oh My Pi（omp），还可切换 Claude Code 和 Codex；滚动内容时标签保持在顶部。npm 和官方 Windows 独立二进制均支持安装、升级和卸载。npm 操作前确认包名、版本和当前 npm 的全局目录；独立二进制只操作归墟管理的副本。环境检查保留开发工具链的版本和路径检测，以及跳转入口。

Oh My Pi 的安装管理顶部显示按 Windows 已保存 PATH 解析的「终端默认 omp」，下方列出已发现的安装数量、来源、路径和版本，并标明哪一份是默认。安装后可另行选择「设为默认 omp」。确认后只调整当前用户的 PATH，不替换旧程序或数据。系统 PATH 中的另一份 `omp` 优先时，归墟不会写入。切换后完全退出并重新打开终端，用 `where.exe omp` 验证；卸载归墟独立版前先点「移除归墟 PATH 条目」。

打开或切换工具标签时会自动统计数据目录，也可手动刷新。会话、配置、缓存等位置按目录树展示，可收起分支、打开所在目录或复制完整路径。已完整统计且有文件的已知缓存和诊断日志会标记「推荐清理」，仅供手动处理；归墟不删除文件、不搬迁数据，也不读取配置或会话正文。

**开发工具 → 内置终端**：选工作目录后打开命令提示符、PowerShell、已安装的 Git Bash 或 Windows 保存的 PATH 中可用的 AI 工具，也可从 AI 命令行点「在内置终端打开」。不会修改 PATH。最多打开 6 个会话，按标签切换；切换标签或离开页面不会结束会话。关闭只结束选中的会话，退出归墟会结束全部会话。需要系统 WebView2；终端输出不写入归墟日志。

**开发工具 → JSON 格式化**：粘贴 JSON 后可格式化（缩进重排，默认保留键的原始顺序，可切「排序键」按字母排）、压缩（去空白单行）或仅校验合法性；解析失败给出错误提示。全程本地处理，不联网、不读写文件，结果可一键复制到剪贴板。

**开发工具 → 二维码生成**：输入文本、网址、名片或 Wi‑Fi 配置即实时渲染二维码，可选尺寸（160/240/320 px）与容错级别（L/M/Q/H），支持复制图片或复制原文。用归墟自带的 go‑qrcode 本地出图，不联网、不保存输入内容。

**桌面快捷方式口径**：托管软件管理页建的链**直指生效版本真身**（不经过归墟中转），归墟在 `state/desktop-links.json` 记账；换版本、装新版顶生效、卸载后自动跟链，链被手删则清账。机主自己放的同名快捷方式一律不覆盖、不改指。归墟本体的快捷方式在「设置 → 常规偏好 → 开机与退出」创建，重复点=改指当前 exe。

**MCP 登记跟版口径**：AI 客户端（Claude Code / Codex / omp）的 mcpServers 里若有 command/args 指向归墟托管目录 `<数据根>\versions\<软件>\` 的登记，在装/卸/切生效版/一键升级后自动改指生效版目录（版本段后的相对路径保留，/ 与 \ 风格照旧）；与桌面链同一时机、同一纪律——没认定生效版就不动，别家路径、裸命令名、含注释的 JSON 档一律不碰，写前备份 `.guixu-bak`。

**Motty → 接入 OMP**：先在 Motty 对指定 SSH 主机开启 MCP 主机授权，再回归墟选择该主机接入。归墟登记只读权限，不改 Motty 授权，不需要常开 Motty 窗口。首次迁移旧资料前须退出 Motty 及其 MCP 后台；迁移后托管版本共用 `<数据根>\data\motty`，卸载版本不删除它。多个版本各有资料时不自动合并。升降级前建议在 Motty 导出备份；过旧的 Motty 不一定能读取新版资料格式。

**网络工具 → frpc 穿透**：以「穿透项目」为一等公民——一份配置 = 一个项目 = 一个实例。版本管理标签与托管页共用同一张版本表列官方发布（只列带官方 SHA-256 的稳定版，数值降序），下载走直连+加速镜像回退、摘要硬校验、字节进度可取消；控制台里结构化新建项目（服务端、传输协议、TLS/加密/压缩、含访客端的隧道规则），或从本机 TOML 导入（v0.53+ 与 v0.x 旧格式都认）。TOML 由项目生成并落在 `<数据根>\data\frpc\`，启动前必过 `frpc verify` 官方校验闸；多实例并行，运行日志 Token 脱敏后上屏，退出归墟带走全部子进程。**释放端口页**把可结束的进程排在最前，并给出可释放/只读/监听/使用中的分类计数。

**系统工具 → WSL 子系统**：页顶分七页签——「就绪检测 / 本机发行版 / 添加实例 / 本体版本 / 端口转发 / USB 直通 / 配置维护」（窄宽度自动收成短标签），整页共用单层滚动。就绪检测逐项体检本机条件；本机发行版集中终端、文件夹、启停、默认、导出 tar / tar.gz / VHDX、移动、克隆、压缩与注销；添加实例统一承接官方商店安装（可保存 / 清除默认安装基目录，仅本次覆盖不改已装实例）及本地 tar、tar.gz、VHDX 导入；配置维护按字段改 `.wslconfig`（内存、处理器、交换、网络模式）与发行版 `/etc/wsl.conf`（systemd、默认用户、DNS 生成），写入前预览确认并备份，不自动关停或重启 WSL。破坏性操作先预览、再输入确认文字执行；端口持久规则仍只落归墟账本 + 运行期回环监听，不写系统 netsh / 防火墙。

**工作台 · 模块目录** —— 托管软件与内置模块按类别一屏纵览：

![工作台 模块目录](assets/screenshots/gx-workbench.png)

## 已登记托管（29 家）

登记 ≠ 安装：不自动下载、启动或接管已在跑的实例。全量实况跑 `guixu spec`。

| 软件 | ID | 分类 | 上游 |
|---|---|---|---|
| AirSnip 轻截 | `airsnip` | 桌面 | bd-dxg/airsnip |
| Argus 任务管理器 | `argus` | 系统 | Ray-lea/Argus |
| Arke 文件管理器 | `arke` | 桌面 | Koimsurai/Arke |
| BC 卸载工具 | `bcu` | 系统 | BCUninstaller/Bulk-Crap-Uninstaller |
| Bili23 Downloader | `bili23` | 桌面 | ScottSloan/Bili23-Downloader |
| CC Switch | `ccswitch` | 开发 | farion1231/cc-switch |
| CrossDesk 远程桌面 | `crossdesk` | 投屏 | kunkundi/crossdesk |
| DBX | `dbx` | 开发 | t8y2/dbx |
| escrcpy | `escrcpy` | 投屏 | viarotel-org/escrcpy |
| FlClash 代理 | `flclash` | 网络 | chen08209/FlClash |
| GoNavi | `gonavi` | 开发 | Syngnat/GoNavi |
| 果核看图 | `guoheview` | 桌面 | 果核官网 |
| HEU KMS Activator | `heukms` | 系统 | zbezj/HEU_KMS_Activator |
| iPhoneMirror 苹果投屏 | `iphonemirror` | 投屏 | RayrenSX/iPhoneMirror |
| Keyviz | `keyviz` | 桌面 | mulaRahul/keyviz |
| MangoDisk | `mangodisk` | 系统 | harry0703/MangoDisk |
| MarkerOn 屏幕标注 | `markeron` | 桌面 | ifer47/markeron |
| Motty | `motty` | 开发 | t8y2/motty |
| OpenIDEA | `openidea` | 开发 | l0ng-ai/openidea |
| PaperTodo 桌面便签 | `papertodo` | 桌面 | snownico0722/PaperTodo |
| Paseo 编排器 | `paseo` | 开发 | getpaseo/paseo |
| PicLite 图轻 | `piclite` | 桌面 | amiaoapp/PicLite |
| Piik 屏幕分享 | `piik` | 投屏 | TNTcraftHIM/Piik |
| QuickLook | `quicklook` | 桌面 | QL-Win/QuickLook |
| Rufus | `rufus` | 系统 | pbatard/rufus |
| Sculta 建模引擎 | `sculta` | 开发 | wrong-nebula/sculta |
| sniplite 截图贴图 | `sniplite` | 桌面 | MrTangLuyao/sniplite |
| TranslucentTB | `translucenttb` | 桌面 | TranslucentTB/TranslucentTB |
| ZenLink | `zenlink` | 投屏 | zenvyzenshiro/zenlink |

另有系统安装检测入口（NanaZip、EarTrumpet、Douzy、Recordly）：只检测、给官方安装入口，不代装。

## 装机口径

每家按声明的资产形态安装，形态由 spec 定，不由现场凑：

| 形态 | 处理 |
|---|---|
| `zip` | 校验后解包，拒绝路径越界与解压炸弹；根目录须有声明的主程序锚点 |
| `bareExe` | 单个便携 EXE，按锚点定名落位，不解压 |
| `msi` | 走系统管理安装（`msiexec /a`）解出载荷 |
| `rar` | 系统 bsdtar 解出；带版本号的主程序归一为锚点定名 |

ZIP 家不许拿 MSI 顶包，反之亦然。首次安装成功自动认定生效；卸载后只剩一版自动选中；装其他版本不覆盖已有选择。

PaperTodo 在「版本管理」可选精简版或独立版，不随归墟分发。精简版需要 x64 .NET 10 桌面运行时，独立版自带运行时。CLI 默认优先选兼容的精简版，也可用 `--variant slim` 或 `--variant standalone` 指定。退出 PaperTodo 后，同一版本可切换安装包（CLI 加 `--switch-variant`），只换程序，不动便签。不同版本的数据互不迁移；目录有随行文件时，归墟拒绝卸载和清理旧版。

**托管页 · 导入本地**：单文件便携形态（Arke、Argus、Rufus、sniplite）点「导入本地 exe」可直接选程序文件，版本号留空时按官方资产名自动识别（兼容浏览器重复下载的 ` (1)` 后缀），也可手动填写；目录型软件仍选版本目录并填版本号。导入先预览、再确认，只复制文件并记账，不切换生效版本，也不改源文件。

## 数据目录

```
guixudata\
├── versions\   托管软件落位（软件/版本两层），起停卸载都在托管页
├── state\      账本 guixu.json + 偏好 + 桌面快捷方式记录 desktop-links.json —— 唯一事实源
├── cache\      上游清单与安装器缓存，删了会重新生成
├── backups\    账本导出快照
├── logs\       运行日志，一天一份
├── runtime\    单实例锁等现场
└── data\       不随软件版本变化的数据
    ├── piik\       Piik 本机服务的配置与日志
    ├── wechat\     微信 ClawBot 受管附件明文（账号账在 state/wechat.json）
    └── fileshare\  局域网快传默认分享根目录及收件箱 inbox\
```

（内置的 TaskbarTB 与 frpc 穿透的版本也在 versions\ 里：versions\taskbartb\<版本>\、versions\frpc\<版本>\，与托管软件同一棵树、同一套账；操作面在各自专属页。）

升级后首次打开归墟，会把旧的 `piik\`、`wechat\`、`fileshare\` 移入同一数据根的 `data\`，并把旧的 `frpc-managed\vX.Y.Z\` 迁入 `versions\frpc\X.Y.Z\`。如果新旧位置同时存在，会报错并保留两边，不覆盖。

默认在 exe 同级；设置 → 存储目录可改绑新目录（只改下次启动位置，不搬文件），目录树实时显示各级大小、文件数与用途。

## 命令行

**一个 exe 两用**：`guixu.exe` 无参开界面，带子命令即命令行。发布版按
`-H=windowsgui` 链接（双击不闪黑窗）；从终端起它时，子命令入口会把输出
自动接回父控制台，cmd/PowerShell 里照常出字。

```
guixu install <id> [版本]      从上游自己装（--dry-run 只看计划，不写盘）
guixu update <id>              查上游有没有比生效版更新的版
guixu selfupdate               给归墟自己升级（--dry-run 只打计划；替换后不自动重启）
guixu upgrade-all              批量查上游并升级（--dry-run 预览）
guixu status <id>              生效版、落位、进程在不在跑、账实漂移
guixu start|stop <id>          起停归墟自己落位里的那份（stop 默认优雅退出）
guixu uninstall <id> <版本>    默认只预览，--confirm <id>@<版本> 才执行
guixu versions <id>            已装版本与上游版本、不可装原因
guixu prune                    以生效版为锚清理旧版（--confirm 才删）
guixu spec [id]                看登记清单或单家的差异面
guixu export-ledger --out f    导出账本（数据根内路径记成 <root>/相对）
guixu import-ledger --in f     从快照补账（默认预览差异，--apply 只补缺）
guixu mcp                      无头 stdio MCP server（七工具面，见下）
guixu check                    工程自检（含发布产物体积预算）
```

## 自更新

归墟给自己升级有一条独立链路（`internal/selfupdate`）：读发布仓库最新正式版 →
逐字节校验 GitHub 官方摘要 → 运行中改名让位、新件顶位（失败即回滚）→ 交接重启。

- **界面上**：设置 → 关于与更新，先「检查更新」，结论为「有可用更新」时出现
  「更新并重启」；点击后逐段回显（下载 → 校验 → 就位），约 2 秒后新实例接班开窗口，
  旧实例让出单实例锁后退出。任何一步失败停在原地报原因，旧版继续可用。
- **命令行上**：`guixu selfupdate` 替换自身但**不自动重启**（CLI 无窗口交接问题），
  `--dry-run` 只看计划。残留的 `<exe>.old` 在下次启动早期自动清理。
- 只从本仓库的 GitHub Releases 取包；资产名口径 `guixu-<tag>-windows-x64.exe`，
  与发布工作流产出一致。

## 接入一款新的便携软件

以 [ripgrep](https://github.com/BurntSushi/ripgrep/releases) 为例，在 `internal/spec` 声明：

```go
var ripgrep = GitHubPortable{
	ID: "ripgrep", Owner: "BurntSushi", Repo: "ripgrep",
	AssetKind: "zip", AssetPattern: "ripgrep-*-x86_64-pc-windows-msvc.zip", Exe: "rg.exe",
}.Spec()
```

`.Spec()` 只生成声明；获准上线时补目录展示字段并 `Register(ripgrep)`。安装、查版本、记账都不必改引擎。前提：上游发布有可比较的版本号和官方 SHA-256；匹配式须能唯一选出目标资产。

## 构建

**日常不需要本地构建**：推 `v*` 标签后，GitHub Actions 在 windows-latest 云端
自检（判据全绿）→ 构建 → 自动发布 Release 附件。本地只想跑一下的话：

```
# 发布版（唯一交付物：双击开界面，带子命令即命令行）
go build -tags guixu_gui -trimpath -ldflags "-s -w -H=windowsgui -X main.Version=vX.Y.Z" -o build/guixu.exe ./cmd/guixu
```

工程自检 `guixu check` 只编进不带标签的开发构建（发布版不装验收工具）：
`go build -trimpath -o build/guixu-cli.exe ./cmd/guixu`。

Windows 构建自动链接 `assets/logo.ico` 多尺寸图标；替换图标后 `go generate ./cmd/guixu` 更新资源对象再构建（syso 已入库，云端直接用）。

## MCP 接入

`guixu mcp` 起一个 stdio MCP server，把归墟接进支持 MCP 的客户端：

- **只读查询**：托管实况（装了什么/跑没跑）、环境体检（工具链版本）、软硬件档案（overview/full 两档）、自身运行日志回读（按日期/级别/关键字，锁死日志目录白名单）。
- **有界出网**：局域网设备发现（每网卡 /24、全局 254 上限）、单目标端口探测（≤200 口、超时钳 3s）——结果含网络信息，工具描述如实申报。
- **默认全关的端口查杀（二段式）**：`prepare` 侦察占用并签发 120 秒一次性令牌，`execute` 复核 pid+路径+启动时间三指纹后才结束进程；系统关键进程与归墟自身永久拒杀。需机主在数据根 `state/mcp-access.json` 写入 `{"portkill": true}` 才放行。

stdout 即协议通道、日志只走 stderr；不进单实例锁、不写任何数据文件。`tools/list` 里没有的能力，客户端永远调不到——这是编译期事实。

## 边界与隐私

- 仅安装通过校验的软件包，仅管理托管目录内的文件；**不改系统主题或其他软件的数据**。
- 开机自启只写当前用户的 Run 键；检查更新只访问发布源，不下载不安装。
- 自更新仅从发布仓库取件并校验官方摘要：摘要不符即删不落位，替换失败自动回滚不留半新半旧，重启只由机主点按钮或显式跑 `guixu selfupdate` 触发，绝不自动进行。
- 脱敏日志仅记录窗口事件与时间，不记录用户名、路径、命令或操作内容，保留期可调。
- 端口查杀默认二次确认；全局热键默认一个不占，只注册机主配置的动作。
- 局域网发现只扫直连私有网段（上限 254 地址）；公网 IP 需显式刷新。
- 测网速对固定测速端点跑一轮 延迟→下行→上行（每腿约 7 秒有界窗，主动出网）：下行只拉，上行只发**随机字节**，不读取也不发送任何本机内容；结果只存带宽数字与节点/对端 IP，代理与否照实标注；测的是到该节点的路径带宽，页面明说"不等于运营商签约速度"。
- 局域网快传：电脑端在「从电脑发送」可选择分享目录，访客可浏览和下载其中的文件；换目录前先停止传输站。手机浏览器可下载、发送文件或传文本便签。默认使用 HTTP 80 端口；若被占用，到高级设置改端口。只在可信网络启动：访问无需口令，上传有单文件限额；便签只在内存中保留，停止后不再监听。
- 微信 ClawBot 凭据（botToken/contextToken）只存本机 `state/wechat.json`，聊天记录只在内存、不落盘；收发是真实出网动作，腾讯 iLink/CDN 端点恒定直连（不走系统代理，避免换出口触发风控）。入站消息在通知开关开启且归墟处于后台（收进托盘、最小化或窗口失焦）时发 Windows 系统气泡：标题带账号备注名，正文最多 80 字（图片/文件/语音/视频给占位摘要）；前台或关闭开关时不发。

## 许可

MIT — Copyright © 2026 hanxi
