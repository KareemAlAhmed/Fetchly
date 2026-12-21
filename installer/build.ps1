# Builds the Fetchly installer: installer\out\Fetchly-Setup-<version>.exe
#
#   powershell -ExecutionPolicy Bypass -File installer\build.ps1
#
# Steps: build the download engine (if Go is installed), publish the app
# self-contained for 64-bit Windows into installer\out\app (with the engine,
# yt-dlp, ffmpeg and their licenses in core\), then compile Fetchly.iss with
# Inno Setup 6 (https://jrsoftware.org/isinfo.php, or: winget install JRSoftware.InnoSetup).
# The version comes from <Version> in Fetchly\Fetchly\Fetchly.csproj.

param(
    # Stop after publishing the app into outpp (build-update.ps1 packages it itself).
    [switch]$AppOnly
)

$ErrorActionPreference = 'Stop'
$here = $PSScriptRoot
$root = Split-Path $here -Parent
$engine = Join-Path $root 'mediadetect'
$project = Join-Path $root 'Fetchly\Fetchly\Fetchly.csproj'
$appOut = Join-Path $here 'out\app'

# 1. The engine. Skipped without Go: the mediadetectd.exe already there is used.
if (Get-Command go -ErrorAction SilentlyContinue) {
    Write-Host 'Building the download engine...'
    Push-Location $engine
    try {
        $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
        $ver = ([xml](Get-Content $project -Raw)).Project.PropertyGroup.Version | Where-Object { $_ } | Select-Object -First 1
        go build -trimpath -ldflags "-s -w -X main.version=$ver" -o mediadetectd.exe ./cmd/mediadetectd
        if ($LASTEXITCODE -ne 0) { throw 'The engine did not build.' }
        # The extension's native messaging host: starts Fetchly for a browser download.
        go build -trimpath -ldflags "-s -w" -o fetchly-host.exe ./cmd/fetchly-host
        if ($LASTEXITCODE -ne 0) { throw 'The browser host did not build.' }
    } finally {
        Pop-Location
        Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }
}
foreach ($tool in 'mediadetectd.exe', 'fetchly-host.exe', 'fetchly-host.json', 'yt-dlp.exe', 'ffmpeg.exe', 'deno.exe') {
    if (-not (Test-Path (Join-Path $engine $tool))) { throw "mediadetect\$tool is missing: the installer would ship without it." }
}

# 2. The app.
Write-Host 'Publishing the app...'
if (Test-Path $appOut) { Remove-Item $appOut -Recurse -Force }
dotnet publish $project -c Release -nologo -v q -o $appOut
if ($LASTEXITCODE -ne 0) { throw 'The app did not publish.' }

# The browser extension, for loading unpacked (Settings > Browser extension shows the folder).
$ext = Join-Path $root 'browser-extension'
if (-not (Test-Path (Join-Path $ext 'manifest.json'))) { throw 'browser-extension\manifest.json is missing.' }
Copy-Item $ext (Join-Path $appOut 'browser-extension') -Recurse

if ($AppOnly) { return }

# 3. The installer.
$iscc = @(
    "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
    "$env:ProgramFiles\Inno Setup 6\ISCC.exe",
    "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe"
) | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) {
    throw 'Inno Setup 6 is not installed (winget install JRSoftware.InnoSetup). The app itself is ready in installer\out\app.'
}
Write-Host 'Compiling the installer...'
& $iscc /Q (Join-Path $here 'Fetchly.iss')
if ($LASTEXITCODE -ne 0) { throw 'Inno Setup failed.' }
Get-ChildItem (Join-Path $here 'out') -Filter 'Fetchly-Setup-*.exe' | Sort-Object LastWriteTime | Select-Object -Last 1 |
    ForEach-Object { Write-Host ("Done: {0} ({1:N0} MB)" -f $_.FullName, ($_.Length / 1MB)) }
