# ─────────────────────────────────────────────────────────────────────────────
# SENTINEL Full-Stack Dev Launcher
# Starts all three backend services in separate terminal windows:
#   1. Python  — FastAPI biometric engine       (port 8000)
#   2. Go      — Analyst API gateway            (port 8080)
#   3. Rust    — Edge ingest service            (port 9090)
#
# Usage:
#   .\start-sentinel.ps1              # start all services
#   .\start-sentinel.ps1 -Service py  # start only Python
#   .\start-sentinel.ps1 -Service go  # start only Go
#   .\start-sentinel.ps1 -Service rs  # start only Rust
# ─────────────────────────────────────────────────────────────────────────────

param(
    [ValidateSet("all", "py", "go", "rs")]
    [string]$Service = "all"
)

$ROOT = $PSScriptRoot

# ── Colour helpers ────────────────────────────────────────────────────────────
function Write-Ok   { param($msg) Write-Host "  [OK] $msg" -ForegroundColor Green }
function Write-Warn { param($msg) Write-Host "  [!!] $msg" -ForegroundColor Yellow }
function Write-Fail { param($msg) Write-Host "  [XX] $msg" -ForegroundColor Red }
function Write-Info { param($msg) Write-Host "  [..] $msg" -ForegroundColor Cyan }

Write-Host ""
Write-Host "  SENTINEL SOVEREIGN STACK LAUNCHER" -ForegroundColor Magenta
Write-Host "  ──────────────────────────────────" -ForegroundColor DarkGray
Write-Host ""

# ── Prerequisite checks ───────────────────────────────────────────────────────

# Refresh machine + user PATH so freshly installed tools are visible
$env:PATH = [System.Environment]::GetEnvironmentVariable("PATH","Machine") + ";" +
            [System.Environment]::GetEnvironmentVariable("PATH","User")

# Go — also check the default MSI install location
$goExe = "go"
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    $fallback = "C:\Program Files\Go\bin\go.exe"
    if (Test-Path $fallback) {
        $goExe = $fallback
        $env:PATH = "C:\Program Files\Go\bin;$env:PATH"
        Write-Warn "go not in PATH — using $fallback (open a new terminal to fix permanently)"
    } else {
        Write-Fail "Go not found. Install with:  winget install GoLang.Go"
        if ($Service -eq "all" -or $Service -eq "go") { exit 1 }
    }
}

if (-not (Get-Command python -ErrorAction SilentlyContinue)) {
    Write-Fail "Python not found. Install from https://python.org"
    if ($Service -eq "all" -or $Service -eq "py") { exit 1 }
}

if (-not (Get-Command cargo -ErrorAction SilentlyContinue)) {
    Write-Fail "Rust/cargo not found. Install from https://rustup.rs"
    if ($Service -eq "all" -or $Service -eq "rs") { exit 1 }
}

# ── Version report ────────────────────────────────────────────────────────────
if ($Service -eq "all" -or $Service -eq "py") {
    $pyVer = python --version 2>&1
    Write-Ok "Python  : $pyVer"
}
if ($Service -eq "all" -or $Service -eq "go") {
    $goVer = & $goExe version 2>&1
    Write-Ok "Go      : $goVer"
}
if ($Service -eq "all" -or $Service -eq "rs") {
    $rsVer = cargo --version 2>&1
    Write-Ok "Rust    : $rsVer"
}
Write-Host ""

# ── Launch helpers ────────────────────────────────────────────────────────────

function Start-Service {
    param(
        [string]$Title,
        [string]$WorkDir,
        [string]$Command,
        [string]$Color = "DarkBlue"
    )
    Write-Info "Starting $Title ..."
    $escaped = $Command -replace '"', '\"'
    Start-Process powershell.exe -ArgumentList @(
        "-NoExit",
        "-Command",
        # Set window title, cd to workdir, then run the command
        "`$host.UI.RawUI.WindowTitle = '$Title'; Set-Location '$WorkDir'; $escaped"
    )
    Start-Sleep -Milliseconds 500
}

# ── 1. Python — FastAPI Biometric Engine ─────────────────────────────────────
if ($Service -eq "all" -or $Service -eq "py") {
    $pyDir = Join-Path $ROOT "services\face_recognition"
    if (-not (Test-Path $pyDir)) {
        Write-Fail "Python service directory not found: $pyDir"
    } else {
        # Prefer .venv if it exists, fall back to global python
        $pyExe = "python"
        $venvPy = Join-Path $pyDir ".venv\Scripts\python.exe"
        if (Test-Path $venvPy) {
            $pyExe = $venvPy
            Write-Info "Using venv Python: $venvPy"
        }
        Start-Service `
            -Title "SENTINEL | Python :8000" `
            -WorkDir $pyDir `
            -Command "& '$pyExe' server.py"
    }
}

# ── 2. Go — Analyst API Gateway ───────────────────────────────────────────────
if ($Service -eq "all" -or $Service -eq "go") {
    $goDir = $ROOT
    $goMain = Join-Path $ROOT "cmd\analyst-api\main.go"
    if (-not (Test-Path $goMain)) {
        Write-Fail "Go analyst-api entry point not found: $goMain"
    } else {
        Start-Service `
            -Title "SENTINEL | Go :8080" `
            -WorkDir $goDir `
            -Command "& '$goExe' run cmd/analyst-api/main.go"
    }
}

# ── 3. Rust — Edge Ingest Service ─────────────────────────────────────────────
if ($Service -eq "all" -or $Service -eq "rs") {
    $rsManifest = Join-Path $ROOT "services\edge_ingest\Cargo.toml"
    if (-not (Test-Path $rsManifest)) {
        Write-Fail "Rust manifest not found: $rsManifest"
    } else {
        Start-Service `
            -Title "SENTINEL | Rust :9090" `
            -WorkDir $ROOT `
            -Command "cargo run --manifest-path services/edge_ingest/Cargo.toml"
    }
}

# ── Summary ───────────────────────────────────────────────────────────────────
Write-Host ""
Write-Host "  Services launched in separate windows:" -ForegroundColor Magenta
if ($Service -eq "all" -or $Service -eq "py") { Write-Ok "Python  FastAPI biometric engine  →  http://127.0.0.1:8000" }
if ($Service -eq "all" -or $Service -eq "go") { Write-Ok "Go      Analyst API gateway       →  http://127.0.0.1:8080" }
if ($Service -eq "all" -or $Service -eq "rs") { Write-Ok "Rust    Edge ingest service       →  http://127.0.0.1:9090" }
Write-Host ""
Write-Host "  To start only one service:" -ForegroundColor DarkGray
Write-Host "    .\start-sentinel.ps1 -Service py   # Python only" -ForegroundColor DarkGray
Write-Host "    .\start-sentinel.ps1 -Service go   # Go only" -ForegroundColor DarkGray
Write-Host "    .\start-sentinel.ps1 -Service rs   # Rust only" -ForegroundColor DarkGray
Write-Host ""
