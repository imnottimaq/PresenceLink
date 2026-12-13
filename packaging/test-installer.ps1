[CmdletBinding()]
param([Parameter(Mandatory)][string]$Version)
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'Run this installer test on a disposable GitHub-hosted Windows runner.'
}
$dist = Join-Path (Split-Path -Parent $PSScriptRoot) 'dist'
$setup = Join-Path $dist "PresenceLink-$Version-windows-x64-setup.exe"
$target = Join-Path $env:RUNNER_TEMP ("PresenceLink test " + [guid]::NewGuid())
$quiet = '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP-'
foreach ($role in 'host','game') {
    $expected = if ($role -eq 'host') { 'DiscordPC.exe' } else { 'GamingPC.exe' }
    $other = if ($role -eq 'host') { 'GamingPC.exe' } else { 'DiscordPC.exe' }
    $options = "$quiet /COMPONENTS=$role /DIR=""$target"""
    $install = Start-Process -FilePath $setup -ArgumentList $options -WindowStyle Hidden -Wait -PassThru
    if ($install.ExitCode) { throw "Setup failed for $role ($($install.ExitCode))." }
    if (Test-Path -LiteralPath "$target\$other") { throw "Wrong role installed for $role." }
    if ((Get-FileHash "$target\$expected").Hash -ne (Get-FileHash "$dist\$expected").Hash) {
        throw "Installed binary differs for $role."
    }
    if (!(Test-Path -LiteralPath "$target\LICENSE")) { throw 'Missing license.' }
    $remove = Start-Process -FilePath "$target\unins000.exe" -ArgumentList $quiet -WindowStyle Hidden -Wait -PassThru
    if ($remove.ExitCode -or (Test-Path -LiteralPath "$target\$expected")) {
        throw "Uninstall failed for $role."
    }
    Write-Host "Verified $role install and uninstall."
}
