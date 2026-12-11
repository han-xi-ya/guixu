# Run from a Windows checkout. -PrepareOnly builds the harness without running it.
[CmdletBinding()]
param([switch] $PrepareOnly)

$ErrorActionPreference = 'Stop'
$launcher = Join-Path ([Environment]::SystemDirectory) 'WindowsSandbox.exe'
if (-not $PrepareOnly -and -not (Test-Path -LiteralPath $launcher -PathType Leaf)) {
    throw 'Windows Sandbox is unavailable. No packages were installed. Use -PrepareOnly to build the harness.'
}

$repo = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) ('guixu-package-test-' + [Guid]::NewGuid().ToString('N'))
$payload = Join-Path $stage 'payload'
$config = Join-Path $stage 'packages.wsb'
try {
    [void][IO.Directory]::CreateDirectory($payload)
    Push-Location -LiteralPath $repo
    try {
        & go test -c -o (Join-Path $payload 'check.exe') ./cmd/guixu
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the package acceptance harness.' }
    } finally { Pop-Location }

    # Only the executable is shared. Output, downloaded files and package
    # registrations remain in the guest. Keep its console open for inspection.
    $escaped = [Security.SecurityElement]::Escape($payload)
    $xml = @"
<Configuration>
  <Networking>Enable</Networking>
  <ClipboardRedirection>Disable</ClipboardRedirection>
  <MappedFolders><MappedFolder>
    <HostFolder>$escaped</HostFolder>
    <SandboxFolder>C:\GuixuCheck</SandboxFolder>
    <ReadOnly>true</ReadOnly>
  </MappedFolder></MappedFolders>
  <LogonCommand><Command>cmd.exe /d /k "set GUIXU_PACKAGE_ACCEPTANCE=sandbox&amp;&amp; C:\GuixuCheck\check.exe -test.run ^TestOfficialPackageAcceptance$ -test.v -test.timeout 12m"</Command></LogonCommand>
</Configuration>
"@
    [IO.File]::WriteAllText($config, $xml)
    if (-not $PrepareOnly) {
        Start-Process -FilePath $launcher -ArgumentList ('"' + $config + '"')
    }
} catch {
    if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
    throw
}
# Keep payload available until the guest closes. The caller can remove stage afterwards.
Write-Output $config
