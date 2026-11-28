<#
.SYNOPSIS
  Stop the running dev app, rebuild it, and start it again.

.EXAMPLE
  .\dev.ps1            # rebuild the web UI and the Go binary, then restart
  .\dev.ps1 -SkipWeb   # only Go changed: skip the (fast) frontend build
  .\dev.ps1 -Stop      # just stop the running app

  Settings persist in .\data (same as `go run ./cmd/holytranscode`).
  Logs go to .\bin\dev.log.
#>
[CmdletBinding()]
param(
    [switch]$SkipWeb,
    [switch]$Stop,
    [int]$WebPort = 8090,
    [int]$QbitPort = 8081,
    [int]$SabPort = 8082
)

$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
Set-Location $root

$binDir = Join-Path $root 'bin'
$exe = Join-Path $binDir 'holytranscode.exe'
$log = Join-Path $binDir 'dev.log'
New-Item -ItemType Directory -Force $binDir | Out-Null

function Stop-App {
    # Any holytranscode process: ours from the last run, or one started with `go run`.
    $procs = Get-Process -Name 'holytranscode' -ErrorAction SilentlyContinue
    if ($procs) {
        $procs | Stop-Process -Force
        $procs | Wait-Process -Timeout 10 -ErrorAction SilentlyContinue
        Write-Host "Stopped $(@($procs).Count) running instance(s)."
    } else {
        Write-Host 'No running instance.'
    }
}

Stop-App
if ($Stop) { return }

# Frontend (embedded into the Go binary, so it must be built first)
if (-not $SkipWeb) {
    Write-Host 'Building web UI...'
    Push-Location (Join-Path $root 'web')
    try {
        if (-not (Test-Path 'node_modules')) { npm install; if ($LASTEXITCODE) { throw 'npm install failed' } }
        npm run build
        if ($LASTEXITCODE) { throw 'web build failed' }
    } finally { Pop-Location }
}

Write-Host 'Building Go binary...'
go build -o $exe ./cmd/holytranscode
if ($LASTEXITCODE) { throw 'go build failed' }

# Make sure nothing else is holding our ports (e.g. a different app on 8080).
foreach ($port in $WebPort, $QbitPort, $SabPort) {
    $owner = Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($owner) {
        $name = (Get-Process -Id $owner.OwningProcess -ErrorAction SilentlyContinue).ProcessName
        throw "Port $port is already in use by '$name' (pid $($owner.OwningProcess)). Free it or pass -WebPort / -QbitPort / -SabPort."
    }
}

$env:WEB_LISTEN = ":$WebPort"
$env:QBIT_LISTEN = ":$QbitPort"
$env:SAB_LISTEN = ":$SabPort"
if (-not $env:DATA_DIR) { $env:DATA_DIR = Join-Path $root 'data' }

Write-Host 'Starting...'
$p = Start-Process -FilePath $exe -WorkingDirectory $root -WindowStyle Hidden `
    -RedirectStandardOutput $log -RedirectStandardError "$log.err" -PassThru

# Wait until the GUI answers.
$url = "http://localhost:$WebPort"
$ok = $false
for ($i = 0; $i -lt 40; $i++) {
    if ($p.HasExited) { break }
    try {
        Invoke-WebRequest -Uri "$url/api/health" -UseBasicParsing -TimeoutSec 2 | Out-Null
        $ok = $true
        break
    } catch { Start-Sleep -Milliseconds 250 }
}

if ($ok) {
    Write-Host ''
    Write-Host "Running (pid $($p.Id))" -ForegroundColor Green
    Write-Host "  GUI:                  $url"
    Write-Host "  Emulated qBittorrent: port $QbitPort"
    Write-Host "  Emulated SABnzbd:     port $SabPort"
    Write-Host "  Log:                  $log"
} else {
    Write-Host 'The app did not start. Last log lines:' -ForegroundColor Red
    foreach ($f in $log, "$log.err") { if (Test-Path $f) { Get-Content $f -Tail 15 } }
    exit 1
}
