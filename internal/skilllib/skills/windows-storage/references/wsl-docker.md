# WSL / Docker 虚拟磁盘收缩（专项细则）

vhdx 通病：**只增不减**——里面删了文件，外面 vhdx 不缩。必须显式压缩，且压缩前要保证盘内空间是真释放了。

## 现状盘点（只读）

```powershell
wsl -l -v                                   # 发行版与状态
Get-ChildItem "$env:LOCALAPPDATA\Packages\*\LocalState\*.vhdx","D:\docker\*.vhdx" -Recurse -EA SilentlyContinue |
  Select FullName,@{n='GB';e={[math]::Round($_.Length/1GB,1)}}
# 经典位置：
#   WSL 发行版  %LOCALAPPDATA%\Packages\<DistroPackage>\LocalState\ext4.vhdx
#   Docker Desktop data-root 默认 %LOCALAPPDATA%\Docker\wsl（docker-desktop + docker-data 两枚）
```

## 判"该不该缩"：先看盘内真实用量

```powershell
wsl -d <发行版> -- df -h /          # 盘内 Used 才是真数据量；vhdx 大小-Used=可回收
docker system df                     # Docker 侧 RECLAIMABLE 直接给可回收量
```
Used 接近 vhdx 大小=没多少可缩，先治源头（清盘内缓存/镜像），别白折腾。

## WSL 发行版收缩（Win11 22H2+ 首选 sparse）

```powershell
wsl --shutdown
wsl --manage <发行版> --set-sparse true    # 之后删除自动回收，一劳永逸
# 存量一次性收缩（不支持 sparse 的老版路径）：
# 1) 盘内先 fstrim：
wsl -d <发行版> -- sudo fstrim -av
# 2) 挂起后 DiskPart 压缩：
$vhdx = "<ext4.vhdx 绝对路径>"
"select vdisk file=`"$vhdx`"`nattach vdisk readonly`ncompact vdisk`ndetach vdisk`nexit" | Out-File -Enc ascii $env:TEMP\cv.txt
Start-Process diskpart -Verb RunAs -Wait -ArgumentList "/s $env:TEMP\cv.txt"
```
注意：sparse 对"整盘快照式回滚"语义有影响，重要发行版先 `wsl --export <名> <tar备份>` 再动（变更前置备份，属纪律）。

## Docker Desktop 侧

- 先 Docker 内清：`docker system prune -a`（**--volumes 会删数据卷，逐条让用户勾**）；构建缓存大头用 `docker builder prune`。
- WSL2 后端的 docker-data.vhdx 收缩：同 WSL 法（`wsl --shutdown` 后对 vhdx compact），或 Docker Desktop 设置里 "Clean / Purge data"（会清，慎）。
- 老 Hyper-V 后端机器：`Optimize-VHD -Path <vhdx> -Mode Full`（需 Hyper-V 模块）。
- 长期大户：data-root 整体挪到数据盘（Docker Desktop → Resources → Advanced → Disk image location），比反复压缩治本。

## 执行纪律

1. `wsl --shutdown` 前先问用户有没有在跑的容器/服务（`wsl -l -v` 的 Running 列）。
2. 压缩期间 vhdx 所在盘要有余量（DiskPart compact 是原地+临时，别在快满的盘上赌）。
3. 复验：收缩后 `wsl` 起得来、`docker ps` 数据在、df 口径记录前后值。

## 避坑

| 现象 | 原因 | 做法 |
|---|---|---|
| compact 完 vhdx 没小 | 盘内没真删/没 fstrim | 先 df 看 Used，回治源头再缩 |
| attach vdisk 报占用 | wsl 没 shutdown 干净 | `wsl --shutdown` + 确认无 vmmem 高占用再挂 |
| 设了 sparse 还涨 | sparse 只管删除回收，写入照涨 | 正常现象，配合定期 prune |
| Docker 更新后多出一枚大 vhdx | 新旧 data-root 并存 | 确认新盘可用后删旧 vhdx（先关 Docker） |
