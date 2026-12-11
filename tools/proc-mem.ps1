# 按任务管理器口径读内存：专用工作集（Private Working Set）+ 完整工作集。
# 用法: powershell -File tools/proc-mem.ps1 -Name guixu-unpacked
param([string]$Name = 'guixu', [int]$Seconds = 8)
foreach ($p in (Get-Process -Name $Name -ErrorAction SilentlyContinue)) {
  Start-Sleep -Seconds $Seconds
  $p.Refresh()
  # 专用工作集 = 任务管理器进程页显示的「内存」；性能计数器名随系统语言本地化，两个都试
  $inst = $p.ProcessName.ToLower()
  $pws = $null
  foreach ($path in @("\Process($inst)\Working Set - Private", "\进程($inst)\专用工作集")) {
    try { $pws = (Get-Counter -Counter $path -ErrorAction Stop).CounterSamples[0].CookedValue; break } catch {}
  }
  $ws = $p.WorkingSet64
  $shared = if ($pws) { ($ws - $pws) } else { $null }
  $fmt = "PID {0}`n  专用工作集（任务管理器口径）  = {1}`n  完整工作集                  = {2:N1} MiB`n  共享页（可被系统丢弃）      = {3}`n  提交内存（页面文件占用）    = {4:N1} MiB`n  来源：{5}"
  $a1 = if ($pws) { '{0:N1} MiB' -f ($pws/1MB) } else { '取不到（计数器名不匹配）' }
  $a3 = if ($null -ne $shared) { '{0:N1} MiB' -f ($shared/1MB) } else { '?' }
  Write-Host ($fmt -f $p.Id, $a1, ($ws/1MB), $a3, ($p.PrivateMemorySize64/1MB), $p.Path)
}
