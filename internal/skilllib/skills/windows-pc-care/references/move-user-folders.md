# 用户目录迁出 C 盘（D 线细则）

默认推荐迁移集：Desktop、Downloads、Documents、Videos、Music、Pictures。
价值锚点：C 盘重装修服时用户数据天然幸存；系统盘占用与快照空间大幅回落；备份面收敛到数据盘。

## 前置判断

目标盘的容量水位、文件系统、可移动性可从归墟 MCP `guixu_sysinfo` 的 volumes 段直读，不用跑 `Get-Volume`；是否同物理盘、是否 BitLocker 加密仍按下面命令查。

1. **目标盘**：NTFS、非可移动盘、剩余 ≥ 当前数据 2 倍；建议结构 `<盘>:\System\桌面` 之类的稳定父目录，**不要直接放盘根**（杀软/索引/权限行为更规矩，也避免误当卷根）。
   先查目标盘与 C 是否同一块物理盘（`Get-Partition -DriveLetter X | Get-Disk`）：同盘分区迁移的收益是**重装/系统崩盘时数据幸存 + 给 C 盘腾地方**，不是性能；单盘机器剩空间告急时先做 C 线清理再谈迁移。
2. **OneDrive 检查**：`%USERPROFILE%\OneDrive` 存在且注册表 `{A8CDFF1C-...}` 或 Desktop 值指向 OneDrive 子目录 → KFM 已接管，先处理（见避坑）。
3. **硬编码提醒**：桌面若被当工作区（脚本、IDE 工程、快捷方式存绝对路径），迁移后旧绝对路径全部失效——先问用户有没有依赖 `C:\Users\<u>\Desktop` 的东西，有则列迁移后批量替换计划。
4. 两个 known folder 不得指向同一目录；目标不得是另一个个人文件夹的父/子（微软文档：互为子集会报"不能将一个文件夹映射为另一个的子文件夹"且之后位置页拒绝再迁）。

## 正路：资源管理器"位置"页

对每个文件夹：属性 → **位置** → 移动 → 选目标目录 → 确认"是否将所有文件移动到新位置"=是。
这条路会同时：改注册表 `User Shell Folders`、搬数据、设 ACL、通知 shell 与已知文件夹 API。**能用就用它。**
批量操作入口（等价 UI 自动化）：
```powershell
$sh = New-Object -ComObject Shell.Application   # 仅用于验证 Namespace，不做移动
```
（无官方命令行直接"移动 known folder"，别用脚本硬模拟点击。）

## 最后手段：注册表直改（位置页缺失/批量脚本化时）

```powershell
$key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders"
# GUID 键名对照：Desktop={754AC886-DF64-4CBA-86FD-F5FFF2C5A214}
#                Downloads={374DE290-123F-4565-9164-39C4925E467B}
#                我的文档=Personal(字符串值)，图片/音乐/视频={1...3} My Pictures/My Music/My Video
New-Item "E:\System\下载" -ItemType Directory -Force
Set-ItemProperty $key "{374DE290-123F-4565-9164-39C4925E467B}" -Value "E:\System\下载" -Type ExpandString
# 先手动把旧目录内容 robocopy /MOVE（保留ACL：/COPY:DAT /DCOPY:DAT），再注销重登
```
- 必须 **REG_EXPAND_SZ**（%USERPROFILE% 风格或绝对路径），写成 SZ 会破坏。
- **注销重登**（或重启 explorer + 重进日志会话）才全量生效；只杀 explorer 不够——部分进程缓存旧路径。
- 同时检查 `HKCU:\...\Explorer\Shell Folders`（已展开的镜像）由系统随重启刷新，别手改它。

## 验证

```powershell
[Environment]::GetFolderPath('Desktop'); [Environment]::GetFolderPath('MyDocuments'); (New-Object -ComObject Shell.Application).Namespace('shell:Desktop').Self.Path
explorer shell:Downloads    # 打开确认落到新盘
```
再抽查：新建文件落新目录、回收站/搜索索引能找到旧文件、依赖程序（截图工具、下载器）写路径正确。

## 回滚

位置页改回 `%USERPROFILE%\Desktop`（或注册表写回默认值）→ 注销。迁走的数据不会自己回来，回滚时同样要搬移。

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| "位置"页没有或移动按钮灰 | OneDrive KFM 接管 | OneDrive 设置→同步停止该文件夹备份（选"保留本地副本"防删云端），再走位置页 |
| 报"目标文件夹是另一文件夹的子集" | 目标嵌套于其他个人文件夹 | 换独立父目录 |
| 迁移后 OneDrive 又把路径改回 | KFM 重新接管 | 彻底停 KFM 或接受 OneDrive 目录即新家 |
| 部分软件还在 C 盘建 `Desktop` 空壳并写进去 | 硬编码绝对路径 | 找到写入方改设置；实在不行建 junction `mklink /J`（下策，排查问题时先拆） |
| 域环境 GPO 把重定向又改回去 | 组策略 Folder Redirection 优先于用户设置 | `gpresult /h` 查策略，找管理员 |
| 迁移中断导致半份数据 | 大目录复制被杀 | robocopy 可续传（同参数重跑即幂等），完成后才改注册表 |
