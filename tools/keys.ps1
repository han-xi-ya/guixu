param([string]$Keys)
Add-Type -AssemblyName System.Windows.Forms
$null = [Reflection.Assembly]::LoadWithPartialName('Microsoft.VisualBasic')
$p = Get-Process guixu -ErrorAction Stop | Select-Object -First 1
[Microsoft.VisualBasic.Interaction]::AppActivate($p.Id) | Out-Null
Start-Sleep -Seconds 1
foreach ($k in ($Keys -split ';')) {
  [System.Windows.Forms.SendKeys]::SendWait($k)
  Start-Sleep -Seconds 1
}
