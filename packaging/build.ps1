[CmdletBinding()]
param(
    [string]$Version = '0.1.0',
    [switch]$UsePreparedCatalog,
    [switch]$BinariesOnly
)
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^\d{1,5}\.\d{1,5}\.\d{1,5}$' -or
    ($Version.Split('.') | Where-Object { [int]$_ -gt 65535 })) {
    throw 'Use a three-part numeric version with each part in 0..65535.'
}
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') {
        throw 'Run this build with Go for Windows x64.'
    }
    New-Item -ItemType Directory -Force -Path '.build', 'dist' | Out-Null
    # CI prepares the catalog once before testing and packages that exact snapshot.
    if (!$UsePreparedCatalog) {
        python internal/catalog/catalog.py
        if ($LASTEXITCODE) { throw 'Game catalog generation failed.' }
    }
    if (!(Test-Path -LiteralPath 'internal/catalog/games.tsv' -PathType Leaf)) {
        throw 'Missing game catalog. Run the build without -UsePreparedCatalog.'
    }

    $channel = if ($env:RELEASE_CHANNEL -eq 'Nightly') { 'Nightly' } else { 'Stable' }
    $flags = "-H windowsgui -s -w -X main.buildVersion=$Version -X main.buildChannel=$channel"
    go build -trimpath -ldflags $flags -o dist/DiscordPC.exe ./cmd/presencelink
    if ($LASTEXITCODE) { throw 'Host build failed.' }
    go build -trimpath -ldflags "$flags -X main.role=Game" -o dist/GamingPC.exe ./cmd/presencelink
    if ($LASTEXITCODE) { throw 'Client build failed.' }
    if ($BinariesOnly) { return }

    $tools = (Resolve-Path '.build').Path
    $compiler = Join-Path $tools 'innosetup-7.1.1-x64.exe'
    $url = 'https://github.com/jrsoftware/issrc/releases/download/is-7_1_1/innosetup-7.1.1-x64.exe'
    $sha = '8a5a6711c3766a6e5fb74f280ba0e3551e719ce94538d901fdbd1f8f9920b3f0'
    if (!(Test-Path -LiteralPath $compiler)) {
        curl.exe --fail --location --silent --show-error --retry 3 -o "$compiler.part" $url
        if ($LASTEXITCODE -or (Get-FileHash "$compiler.part").Hash -ne $sha) { throw 'Compiler download failed verification.' }
        Move-Item -LiteralPath "$compiler.part" -Destination $compiler
    }
    if ((Get-FileHash $compiler).Hash -ne $sha) { throw 'Unexpected Inno Setup checksum.' }
    $inno = Join-Path $tools 'inno-7.1.1'
    $argsList = '/PORTABLE=1 /CURRENTUSER /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /DIR="' + $inno + '"'
    $install = Start-Process -FilePath $compiler -ArgumentList $argsList -WindowStyle Hidden -Wait -PassThru
    if ($install.ExitCode) { throw "Inno Setup bootstrap failed ($($install.ExitCode))." }

    & "$inno\ISCC.exe" /Qp "/DAppVersion=$Version" 'packaging\PresenceLink.iss'
    if ($LASTEXITCODE) { throw 'Installer build failed.' }

    $files = @('dist\DiscordPC.exe','dist\GamingPC.exe','README.md','LICENSE','licenses/go-LICENSE.txt','licenses/sys-LICENSE.txt','licenses/winio-LICENSE.txt')
    $portable = "dist\PresenceLink-$Version-windows-x64-portable.zip"
    Compress-Archive -LiteralPath $files -DestinationPath $portable -Force
    $checksums = Get-FileHash -LiteralPath $portable,"dist\PresenceLink-$Version-windows-x64-setup.exe" |
        ForEach-Object { "$($_.Hash.ToLowerInvariant())  $(Split-Path $_.Path -Leaf)" }
    # Release jobs verify this file with sha256sum on Linux.
    ($checksums -join "`n") + "`n" | Set-Content -NoNewline -Encoding ascii 'dist\SHA256SUMS.txt'
} finally {
    Pop-Location
}
