#Requires -Version 5.1
<#
.SYNOPSIS
  SENTINEL Development Stack Orchestrator
  Starts Go, Rust, Python services and the React web UI with a single command.

.DESCRIPTION
  Orchestrates the entire SENTINEL local dev stack:
    * Infra (optional): docker compose - Postgres, Timescale, Redpanda, MinIO,
                        Vault, OPA, Jaeger, Prometheus, Grafana
    * Go services    : analyst-api, fusion-engine, evidence-ledger,
                        fleet-controller, policy-enforcer, attestation-service,
                        satellite-ingestor, sentinel-verifier, edge-node
    * Go (CCTV)      : cctv-server
    * Rust service   : edge-ingest (services/edge_ingest)
    * Python services: face-recognition (services/face_recognition, port 8000),
                        geo-analyst (services/geo_analyst, port 8091)
    * Web UI (Vite)  : analyst-ui (web/, port 5173)

  All child processes are tracked and torn down on Ctrl+C.
  Logs are colour-coded and prefixed per service.

.PARAMETER Infra
  Also start docker-compose infrastructure (infra + observability profiles)
  and wait for health checks before launching application services.

.PARAMETER NoInfraWait
  When -Infra is used, skip the health-check wait and launch services immediately.

.PARAMETER Only
  Comma-separated list of service groups to start: go,rust,python,web,cctv
  Default: all groups are started.

.PARAMETER Except
  Comma-separated list of service groups to skip.

.PARAMETER DryRun
  Print the startup plan without launching any processes.

.EXAMPLE
  .\scripts\dev-start.ps1 -Infra
  Start everything including dockerized infra + observability.

.EXAMPLE
  .\scripts\dev-start.ps1 -Only go,python,web
  Start only Go, Python, and Web UI services (assumes infra is running).

.EXAMPLE
  .\scripts\dev-start.ps1 -Except cctv,rust
  Start all except CCTV server and Rust edge-ingest.
#>

[CmdletBinding()]
param(
    [switch]$Infra,
    [switch]$NoInfraWait,
    [switch]$LaunchDocker,
    [switch]$NoLaunchDocker,
    [string[]]$Only = @(),
    [string[]]$Except = @(),
    [switch]$DryRun
)

$ErrorActionPreference = "Stop"
$ScriptRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Resolve-Path (Join-Path $ScriptRoot "..")

# -- .env auto-initialization (DEV ONLY, crypto-random secrets) ----------------
#   - NEVER commits these values; never uses them in prod.
#   - Will CREATE .env if missing; will NEVER overwrite an existing .env.
#   - If .env exists but required placeholders are still present, warns.
function New-CryptoBytes([int]$n) {
    $buf = New-Object byte[] $n
    ([System.Security.Cryptography.RandomNumberGenerator]::Create()).GetBytes($buf)
    return $buf
}
function New-CryptoHex([int]$bytes=32) {
    return (New-CryptoBytes $bytes | ForEach-Object ToString x2) -join ""
}
function New-CryptoBase64Url([int]$bytes=32) {
    $b = New-CryptoBytes $bytes
    return [Convert]::ToBase64String($b) -replace '\+','-' -replace '/','_' -replace '=+$',''
}
function New-StrongPassword([int]$len=36) {
    $upper  = [char[]]"ABCDEFGHJKLMNPQRSTUVWXYZ"
    $lower  = [char[]]"abcdefghijkmnpqrstuvwxyz"
    $digits = [char[]]"23456789"
    $sym    = [char[]]"!@#%^&*_-+=."
    $all    = $upper + $lower + $digits + $sym
    $rng    = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    do {
        $chars = New-Object System.Collections.Generic.List[char]
        for ($i=0; $i -lt $len; $i++) {
            $idx = New-Object byte[] 4
            $rng.GetBytes($idx)
            $ui  = [BitConverter]::ToUInt32($idx, 0)
            $chars.Add($all[[int]($ui % $all.Length)])
        }
        $s = $chars -join ""
    } while ($s -notmatch '[A-Z]' -or $s -notmatch '[a-z]' -or $s -notmatch '\d' -or $s -notmatch '[!@#%^&*_\-+=.]')
    return $s
}
function Initialize-SentinelDotEnv {
    $envFile = Join-Path $RepoRoot ".env"
    $placeholderPrefix = "your_"
    if (Test-Path $envFile) {
        # Scan for the critical docker-compose `:?` required vars
        $contents = Get-Content $envFile -Raw
        $missingVault = $false
        if ($contents -notmatch '(?m)^\s*VAULT_DEV_TOKEN\s*=\s*(.+)$') { $missingVault = $true }
        else {
            $val = $matches[1] -replace '^"(.*)"$','$1' -replace "^'(.*)'$",'$1'
            if ([string]::IsNullOrWhiteSpace($val) -or $val.StartsWith($placeholderPrefix)) { $missingVault = $true }
        }
        if ($missingVault) {
            Write-Status "ENV" ".env exists but VAULT_DEV_TOKEN is unset/placeholder - docker compose will :?-abort." "yellow"
            Write-Status "ENV" "Run  init-env.cmd /force  to regenerate with secure dev defaults." "yellow"
        } else {
            Write-Status "ENV" ".env present and VAULT_DEV_TOKEN set - OK." "green"
        }
        return
    }
    # Write a secure dev-only .env with crypto-random secrets
    Write-Status "ENV" ".env missing - generating secure DEV-only defaults..." "yellow"
    $pgPass      = New-StrongPassword 40
    $tsPass      = New-StrongPassword 40
    $minioPass   = New-StrongPassword 40
    $jwtKey      = New-CryptoHex 48
    $aesKey      = New-CryptoBase64Url 32
    $superKey    = New-CryptoHex 32
    $vaultToken  = "sentinel-dev-" + (New-CryptoHex 24)
    $neo4jPass   = New-StrongPassword 28
    $grafanaPass = New-StrongPassword 24

    $stamp = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
    $lines = @(
        "# =============================================================================="
        "# SENTINEL Sovereign Defense Platform - AUTO-GENERATED DEV ENVIRONMENT"
        "# Generated: $stamp"
        "# CRITICAL:"
        "#   * Do NOT commit this file to VCS (.env is listed in .gitignore)."
        "#   * ALL values below are local-dev-only ephemeral crypto-random material."
        "#   * In production, override EVERY secret via runtime injection (Vault / K8s)."
        "#   * Do NOT build-time bake these into Docker ARGs or ENV defaults (policy)."
        "# =============================================================================="
        ""
        "# -- Postgres + pgvector --"
        "POSTGRES_USER=sentinel"
        "POSTGRES_PASSWORD=$pgPass"
        "POSTGRES_DB=sentinel_db"
        "POSTGRES_PORT=5433"
        "POSTGRES_HOST=127.0.0.1"
        "DATABASE_URL=postgresql://sentinel:$pgPass@127.0.0.1:5433/sentinel_db"
        ""
        "# -- Root Superuser Credentials --"
        "SUPERUSER_CALLSIGN=SUPERUSER"
        "SUPERUSER_SECRET_KEY=$superKey"
        "SUPERUSER_NAME=Sovereign Administrator"
        "SUPERUSER_DEPARTMENT=Sovereign Defense Command - Root Authority"
        "SUPERUSER_CLEARANCE=TOP SECRET // SOVEREIGN ADMIN // NOFORN"
        "SUPERUSER_CAC_ID=CAC-ROOT-NG-001"
        ""
        "# -- Ports & URLs --"
        "PYTHON_AI_HOST=127.0.0.1"
        "PYTHON_AI_PORT=8000"
        "PYTHON_AI_URL=http://127.0.0.1:8000"
        "ANALYST_API_HOST=127.0.0.1"
        "ANALYST_API_PORT=8080"
        "ANALYST_API_URL=http://127.0.0.1:8080"
        ""
        "# -- Cryptographic Keys --"
        "JWT_SECRET_KEY=$jwtKey"
        "ED25519_ROT_KEY_ID=ed25519_rot_kid_7fa1"
        "TPM_PCR0_QUOTE_SLOT=TPM2_PCR0"
        "AES_GCM_ENCRYPTION_KEY=$aesKey"
        ""
        "# -- TimescaleDB --"
        "TIMESCALE_USER=sentinel_ts"
        "TIMESCALE_PASSWORD=$tsPass"
        "TIMESCALE_DB=sentinel_timeseries"
        "TIMESCALE_PORT=5434"
        "SENTINEL_TIMESCALE_DSN=postgresql://sentinel_ts:$tsPass@127.0.0.1:5434/sentinel_timeseries"
        ""
        "# -- Kafka / Redpanda event bus --"
        "SENTINEL_KAFKA_BROKERS=localhost:19092"
        "SENTINEL_KAFKA_TLS=false"
        "SENTINEL_KAFKA_SASL_USER="
        "SENTINEL_KAFKA_SASL_PASS="
        ""
        "# -- Neo4j knowledge graph (leave unset for in-memory dev default) --"
        "SENTINEL_NEO4J_URI=bolt://localhost:7687"
        "SENTINEL_NEO4J_USER=neo4j"
        "SENTINEL_NEO4J_PASSWORD=$neo4jPass"
        "SENTINEL_NEO4J_DATABASE=neo4j"
        ""
        "# -- HashiCorp Vault (DEV TOKEN - do not use in prod; use AppRole/K8s auth) --"
        "VAULT_ADDR=http://127.0.0.1:8200"
        "VAULT_DEV_TOKEN=$vaultToken"
        "VAULT_TOKEN=$vaultToken"
        "VAULT_ROLE_ID="
        "VAULT_SECRET_ID="
        "VAULT_APPROLE_MOUNT=approle"
        "VAULT_K8S_ROLE=sentinel-service"
        "VAULT_K8S_MOUNT=kubernetes"
        "VAULT_TRANSIT_MOUNT=transit"
        "VAULT_KV_MOUNT=secret"
        "VAULT_PKI_MOUNT=pki"
        ""
        "# -- mTLS (Go gateway to Python AI service) --"
        "SENTINEL_MTLS_ENABLED=false"
        "SENTINEL_MTLS_CERT_FILE=/etc/sentinel/certs/client.crt"
        "SENTINEL_MTLS_KEY_FILE=/etc/sentinel/certs/client.key"
        "SENTINEL_MTLS_CA_FILE=/etc/sentinel/certs/ca.crt"
        "SENTINEL_TLS_SKIP_VERIFY=false"
        ""
        "# -- OPA policy directory --"
        "SENTINEL_POLICY_DIR=./internal/policy/opa/policies"
        ""
        "# -- MinIO object store --"
        "MINIO_ROOT_USER=sentinel_minio"
        "MINIO_ROOT_PASSWORD=$minioPass"
        ""
        "# -- Grafana observability --"
        "GRAFANA_ADMIN_USER=sentinel_admin"
        "GRAFANA_ADMIN_PASSWORD=$grafanaPass"
        ""
        "# -- React Analyst Web UI (Vite dev server) --"
        "#    VITE_PORT=5173 avoids the Grafana 3000 port collision."
        "#    VITE_* vars are injected by Vite into import.meta.env at runtime."
        "VITE_PORT=5173"
        "VITE_API_BASE_URL=http://127.0.0.1:8000"
        "VITE_ANALYST_API_URL=http://127.0.0.1:8080"
        ""
        "# -- Maxar Vantor Hub (leave blank if unused; requires user-provided creds) --"
        "MAXAR_USERNAME="
        "MAXAR_PASSWORD="
        "MAXAR_API_KEY="
        "MAXAR_BASE_URL=https://api.maxar.com"
        "MAXAR_TOKEN_URL=https://account.maxar.com/auth/realms/mds/protocol/openid-connect/token"
        ""
    )
    Set-Content -Path $envFile -Value $lines -Encoding UTF8
    Write-Status "ENV" "Generated secure DEV .env: $envFile" "green"
    Write-Status "ENV" "CRYPTO-ALERTS: .env auto-generated. Do NOT commit. Use runtime injection in prod." "bg_red"
}

# -- Docker daemon connectivity check (auto-launch Docker Desktop on Windows) --
function Test-DockerDaemon([bool]$allowLaunch=$true, [int]$timeoutSec=120) {
    function _PingDocker {
        try {
            $null = & docker version --format '{{.Server.Version}}' 2>$null
            return ($LASTEXITCODE -eq 0)
        } catch { return $false }
    }
    function _PipeExists([string]$path) {
        try {
            return [bool]([System.IO.Directory]::GetFiles("\\.\pipe\") | Where-Object { $_ -eq $path })
        } catch { return $false }
    }

    if (_PingDocker) {
        $sv = & docker version --format '{{.Server.Version}}' 2>$null
        $se = & docker version --format '{{.Server.Os}}/{{.Server.Arch}}' 2>$null
        Write-Status "DOCKER" "Engine OK: v$sv ($se)" "green"
        return $true
    }

    # Not responding - diagnose the common failure modes on Windows
    $osInfo = ""
    try {
        $osInfo = (Get-CimInstance Win32_OperatingSystem -ErrorAction SilentlyContinue).Caption
    } catch {}
    if ($osInfo -match "Windows") {
        $linPipe  = "\\.\pipe\dockerDesktopLinuxEngine"
        $winPipe  = "\\.\pipe\docker_engine"
        $linOk = _PipeExists $linPipe
        $winOk = _PipeExists $winPipe
        Write-Status "DOCKER" "Engine unreachable. Pipe probes: LinuxEngine=$linOk, WinEngine=$winOk" "yellow"

        if ($allowLaunch -and -not $NoLaunchDocker) {
            $ddExeCandidates = @(
                "${env:ProgramFiles}\Docker\Docker\Docker Desktop.exe",
                "${env:ProgramFiles(x86)}\Docker\Docker\Docker Desktop.exe",
                "${env:LOCALAPPDATA}\Programs\Docker\Docker\Docker Desktop.exe"
            )
            $ddExe = $ddExeCandidates | Where-Object { Test-Path $_ } | Select-Object -First 1
            if (-not $ddExe) {
                Write-Status "DOCKER" "Docker Desktop installer not found on disk. Please install Docker Desktop from https://www.docker.com/ then re-run." "red"
                return $false
            }
            Write-Status "DOCKER" "Launching Docker Desktop from: $ddExe" "cyan"
            try {
                Start-Process -FilePath $ddExe
            } catch {
                Write-Status "DOCKER" "Failed to launch Docker Desktop: $($_.Exception.Message)" "red"
                return $false
            }
        } elseif ($NoLaunchDocker) {
            Write-Status "DOCKER" "-NoLaunchDocker set - skipping auto-start. Please start Docker Desktop manually." "yellow"
            return $false
        } else {
            Write-Status "DOCKER" "Please start Docker Desktop (system tray -> Start), or re-run with -LaunchDocker to auto-start." "red"
            return $false
        }

        $deadline = (Get-Date).AddSeconds($timeoutSec)
        $attempt = 0
        while ((Get-Date) -lt $deadline) {
            $attempt++
            Start-Sleep -Seconds 3
            if (_PingDocker) {
                $sv = & docker version --format '{{.Server.Version}}' 2>$null
                Write-Status "DOCKER" "Engine online after ~$($attempt*3)s: v$sv" "green"
                return $true
            }
            $remain = [math]::Max(0,[math]::Round(($deadline-(Get-Date)).TotalSeconds))
            Write-Status "DOCKER" "Waiting for Docker Engine... ($remain`s remaining, attempt $attempt)" "yellow"
        }
        Write-Status "DOCKER" "Timed out after ${timeoutSec}s. Docker Desktop may still be starting - retry in ~30s, or open Docker Desktop to check WSL2/Hyper-V provisioning." "red"
        return $false
    }

    # Non-Windows (Linux/Mac/WSL1 shell without Docker Desktop): just report
    Write-Status "DOCKER" "Engine unreachable. Start the Docker daemon (dockerd / service docker start) and retry." "red"
    return $false
}

# -- ANSI colour helpers (PS5 compatible via VT escape) ------------------------
$script:HaveVT = $false
try {
    [void][Console]::CursorVisible
    $script:HaveVT = $true
} catch {}

$ESC = [char]27
$colours = @{
    "reset"      = "$ESC[0m"
    "dim"        = "$ESC[2m"
    "bold"       = "$ESC[1m"
    "red"        = "$ESC[31m"
    "green"      = "$ESC[32m"
    "yellow"     = "$ESC[33m"
    "blue"       = "$ESC[34m"
    "magenta"    = "$ESC[35m"
    "cyan"       = "$ESC[36m"
    "white"      = "$ESC[37m"
    "bg_red"     = "$ESC[41m"
    "bg_green"   = "$ESC[42m"
    "bg_yellow"  = "$ESC[43m"
    "bg_blue"    = "$ESC[44m"
    "bg_magenta" = "$ESC[45m"
    "bg_cyan"    = "$ESC[46m"
}
function c([string]$k) { if ($script:HaveVT) { return $colours[$k] } else { return "" } }

# -- Logging with prefix -------------------------------------------------------
function Write-Status([string]$tag, [string]$msg, [string]$color = "white") {
    $ts = Get-Date -Format "HH:mm:ss"
    Write-Host "$(c dim)$ts$(c reset) $(c bold)$(c $color)[$($tag.PadRight(12))]$(c reset) $msg"
}
function Write-Header([string]$msg) {
    Write-Host ""
    Write-Host "$(c bold)$(c cyan)--- $(c reset)$(c bold)$msg$(c reset)$(c cyan) ---$(c reset)"
}

# -- Prerequisite checks -------------------------------------------------------
function Test-Command([string]$cmd) {
    return [bool](Get-Command $cmd -ErrorAction SilentlyContinue)
}

function Invoke-PrereqChecks($groups) {
    $fail = 0
    Write-Status "STACK" "Checking prerequisites..." "cyan"

    if ($groups -contains "go" -or $groups -contains "cctv") {
        if (-not (Test-Command "go")) { Write-Status "FAIL" "go not found on PATH" "red"; $fail++ }
        else { $v = & go version; Write-Status "GO" $v "green" }
    }
    if ($groups -contains "rust") {
        if (-not (Test-Command "cargo")) { Write-Status "FAIL" "cargo not found on PATH" "red"; $fail++ }
        else { $v = & cargo --version; Write-Status "RUST" $v "green" }
    }
    if ($groups -contains "python") {
        $py = $null; foreach ($c_ in @("python3","python","py")) { if (Test-Command $c_) { $py = $c_; break } }
        if (-not $py) { Write-Status "FAIL" "python not found on PATH" "red"; $fail++ }
        else { $v = & $py --version 2>&1; Write-Status "PYTHON" "$py $v" "green" }
        $script:PyCmd = $py
    }
    if ($groups -contains "web") {
        if (-not (Test-Command "npm")) { Write-Status "FAIL" "npm not found on PATH" "red"; $fail++ }
        else { $v = & npm --version; Write-Status "NPM" "npm $v" "green" }
    }
    if ($Infra) {
        if (-not (Test-Command "docker")) { Write-Status "FAIL" "docker not found on PATH" "red"; $fail++ }
        else { $v = & docker --version; Write-Status "DOCKER" $v "green" }
    }
    if ($fail -gt 0) { throw "$fail prerequisite(s) missing - aborting." }
    Write-Status "STACK" "Prerequisites OK." "green"
}

# -- Resolve active service groups ---------------------------------------------
#    -Only / -Except accept [string[]] arrays and each element may itself be
#    delimited by comma, semicolon, or whitespace — so all of these work:
#        -Except go,cctv,rust           (single comma-separated string)
#        -Except go cctv rust           (separate args: string array)
#        -Except "go; cctv, rust"       (mixed single-arg delimiters)
function Resolve-Groups() {
    $all = @("go","rust","python","web","cctv")
    $active = $all

    function _SplitAny($values) {
        if ($null -eq $values) { return @() }
        $tokens = @()
        foreach ($v in $values) {
            if ([string]::IsNullOrWhiteSpace($v)) { continue }
            $tokens += ($v -split '[,\s;]+' | ForEach-Object { $_.Trim().ToLower() } | Where-Object { $_ })
        }
        return $tokens | Select-Object -Unique
    }

    if ($Only -and ($Only.Count -gt 0)) {
        $active = _SplitAny $Only
        $bad = $active | Where-Object { $_ -notin $all }
        if ($bad) { throw "Unknown -Only group(s): $($bad -join ', '). Valid: $($all -join ', ')" }
    }
    if ($Except -and ($Except.Count -gt 0)) {
        $skip = _SplitAny $Except
        $bad = $skip | Where-Object { $_ -notin $all }
        if ($bad) { throw "Unknown -Except group(s): $($bad -join ', '). Valid: $($all -join ', ')" }
        $active = $active | Where-Object { $_ -notin $skip }
    }
    return $active
}

# -- Service definitions -------------------------------------------------------
function Build-ServiceTable($groups) {
    $svc = @()

    if ($groups -contains "go") {
        $goCmds = @(
            @{ name="analyst-api";      args=@("run","./cmd/analyst-api");          tag="GO-analyst";  color="blue"    },
            @{ name="fusion-engine";    args=@("run","./cmd/fusion-engine");        tag="GO-fusion";   color="cyan"    },
            @{ name="evidence-ledger";  args=@("run","./cmd/evidence-ledger");      tag="GO-ledger";   color="magenta" },
            @{ name="fleet-controller"; args=@("run","./cmd/fleet-controller");     tag="GO-fleet";    color="yellow"  },
            @{ name="policy-enforcer";  args=@("run","./cmd/policy-enforcer");      tag="GO-policy";   color="bg_blue" },
            @{ name="attestation-svc";  args=@("run","./cmd/attestation-service");  tag="GO-attest";   color="bg_magenta" },
            @{ name="satellite-ingest"; args=@("run","./cmd/satellite-ingestor");   tag="GO-sat";      color="bg_cyan" },
            @{ name="sentinel-verif";   args=@("run","./cmd/sentinel-verifier");    tag="GO-verify";   color="green"   },
            @{ name="edge-node";        args=@("run","./cmd/edge-node");            tag="GO-edge";     color="bg_green" }
        )
        foreach ($g in $goCmds) {
            $svc += @{
                Name       = "go-$($g.name)"
                FilePath   = "go"
                Args       = $g.args
                WorkingDir = $RepoRoot.Path
                Tag        = $g.tag
                Color      = $g.color
                Group      = "go"
            }
        }
    }

    if ($groups -contains "cctv") {
        $svc += @{
            Name       = "go-cctv-server"
            FilePath   = "go"
            Args       = @("run","./cmd/server")
            WorkingDir = Join-Path $RepoRoot "cctv-system"
            Tag        = "GO-cctv"
            Color      = "bg_yellow"
            Group      = "cctv"
        }
    }

    if ($groups -contains "rust") {
        $svc += @{
            Name       = "rust-edge-ingest"
            FilePath   = "cargo"
            Args       = @("run")
            WorkingDir = Join-Path $RepoRoot "services/edge_ingest"
            Tag        = "RUST-ingest"
            Color      = "red"
            Group      = "rust"
        }
    }

    if ($groups -contains "python") {
        $svc += @{
            Name       = "py-face-recognition"
            FilePath   = $script:PyCmd
            Args       = @("server.py")
            WorkingDir = Join-Path $RepoRoot "services/face_recognition"
            Tag        = "PY-face"
            Color      = "bg_red"
            Group      = "python"
        }
        $svc += @{
            Name       = "py-geo-analyst"
            FilePath   = $script:PyCmd
            Args       = @("maxar_service.py")
            WorkingDir = Join-Path $RepoRoot "services/geo_analyst"
            Tag        = "PY-geo"
            Color      = "yellow"
            Group      = "python"
        }
    }

    if ($groups -contains "web") {
        $svc += @{
            Name       = "web-analyst-ui"
            FilePath   = "npm"
            Args       = @("run","dev")
            WorkingDir = Join-Path $RepoRoot "web"
            Tag        = "WEB-ui"
            Color      = "bg_magenta"
            Group      = "web"
        }
    }

    return $svc
}

# -- Process tracking + output piping ------------------------------------------
$script:Running = New-Object 'System.Collections.Generic.List[object]'

function Stop-AllChildren {
    Write-Header "TEARDOWN"
    $count = if ($null -ne $script:Running) { $script:Running.Count } else { 0 }
    Write-Status "STACK" "Stopping $count service(s)..." "yellow"
    $sorted = @()
    if ($null -ne $script:Running) {
        $sorted = $script:Running | Sort-Object { $_.StartTime } -Descending
    }
    foreach ($r in $sorted) {
        try {
            $proc = Get-Process -Id $r.Id -ErrorAction SilentlyContinue
            if ($proc -and -not $proc.HasExited) {
                Write-Status $r.Tag "-> SIGTERM (PID $($r.Id))" "yellow"
                Stop-Process -Id $r.Id -Force -ErrorAction SilentlyContinue
                Start-Sleep -Milliseconds 200
            }
        } catch {}
    }
    if ($Infra) {
        Write-Status "DOCKER" "Tearing down compose stack..." "yellow"
        Push-Location $RepoRoot
        try { & docker compose down 2>&1 | Out-Null } catch {}
        Pop-Location
    }
    Write-Status "STACK" "All services stopped." "green"
}

# Ctrl+C handler via Win32 SetConsoleCtrlHandler
Add-Type @"
using System;
using System.Runtime.InteropServices;
public class CtrlC {
    public delegate bool HandlerRoutine(CtrlTypes ctrlType);
    public enum CtrlTypes { CTRL_C_EVENT=0, CTRL_BREAK_EVENT=1, CTRL_CLOSE_EVENT=2, CTRL_LOGOFF_EVENT=5, CTRL_SHUTDOWN_EVENT=6 }
    [DllImport("Kernel32.dll", SetLastError=true)] public static extern bool SetConsoleCtrlHandler(HandlerRoutine handler, bool add);
}
"@

$script:Exiting = $false
$script:CtrlHandler = [CtrlC+HandlerRoutine]{
    param([CtrlC+CtrlTypes]$t)
    if (-not $script:Exiting) {
        $script:Exiting = $true
        Write-Host ""
        Stop-AllChildren
    }
    return $true
}
[void][CtrlC]::SetConsoleCtrlHandler($script:CtrlHandler, $true)

function Launch-Service($svc) {
    $tag = $svc.Tag
    $color = $svc.Color
    $colorEsc = if ($script:HaveVT) { $colours[$color] } else { "" }
    Write-Status $tag "-> launching $(c dim)$(c reset) $($svc.FilePath) $($svc.Args -join ' ')" $color

    if ($DryRun) { return }

    try {
        $psi = New-Object System.Diagnostics.ProcessStartInfo
        # On Windows, UseShellExecute=$false cannot resolve bare command names that
        # are .cmd/.bat/.ps1 wrappers (e.g. "npm" -> "npm.cmd").
        # Strategy: look for a .cmd variant first (safe for ProcessStartInfo),
        # then .exe, then fall back to cmd.exe /c as a wrapper so the shell
        # can resolve the name itself.
        $resolvedFile = $svc.FilePath
        $resolvedArgs = $svc.Args
        $cmdVariant = Get-Command ($svc.FilePath + '.cmd') -ErrorAction SilentlyContinue
        $exeVariant  = Get-Command ($svc.FilePath + '.exe') -ErrorAction SilentlyContinue
        if ($null -ne $cmdVariant) {
            $resolvedFile = $cmdVariant.Source
        } elseif ($null -ne $exeVariant) {
            $resolvedFile = $exeVariant.Source
        } else {
            # Wrap via cmd.exe so the shell resolves .cmd/.bat wrappers
            $resolvedFile = "$env:ComSpec"           # cmd.exe
            $resolvedArgs = @('/c', $svc.FilePath) + $svc.Args
        }
        $psi.FileName = $resolvedFile

        # --- Cross-runtime argument portability fix ---
        # PS5/.NET Framework 4.x: ProcessStartInfo.ArgumentList does NOT EXIST
        # (introduced in .NET Core 2.1). $psi.ArgumentList is $null -> .Add()
        # on $null -> null-ref crash. Fallback to $psi.Arguments (space-joined
        # with quote-around-if-has-space quoting, same semantics as ArgumentList).
        if ($null -ne $psi.ArgumentList) {
            foreach ($a in $resolvedArgs) { [void]$psi.ArgumentList.Add($a) }
        } else {
            $quoted = @()
            foreach ($a in $resolvedArgs) {
                if ([string]::IsNullOrEmpty($a)) { $quoted += '""' }
                elseif ($a -match '\s|"') { $quoted += '"' + ($a -replace '"','\"') + '"' }
                else { $quoted += $a }
            }
            $psi.Arguments = $quoted -join ' '
        }

        $psi.WorkingDirectory = $svc.WorkingDir
        $psi.UseShellExecute = $false
        $psi.RedirectStandardOutput = $true
        $psi.RedirectStandardError = $true
        $psi.CreateNoWindow = $true
        # UseShellExecute must be $false before EnvironmentVariables is touched
        # on .NET Framework; it is.  Seed SENTINEL_ENV=dev.
        if ($null -ne $psi.EnvironmentVariables) {
            $psi.EnvironmentVariables["SENTINEL_ENV"] = "dev"
        }

        $envPath = Join-Path $RepoRoot ".env"
        if ($null -ne $psi.EnvironmentVariables -and (Test-Path $envPath)) {
            try {
                Get-Content $envPath | ForEach-Object {
                    if ($_ -match '^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$') {
                        $k = $matches[1]
                        $v = $matches[2] -replace '^"(.*)"$','$1' -replace "^'(.*)'$",'$1'
                        if (-not [string]::IsNullOrWhiteSpace($k) -and -not $psi.EnvironmentVariables.ContainsKey($k)) {
                            try { $psi.EnvironmentVariables[$k] = $v } catch { <# ignore pre-existing system vars #> }
                        }
                    }
                }
            } catch {}
        }

        $proc = New-Object System.Diagnostics.Process
        $proc.StartInfo = $psi
        $proc.EnableRaisingEvents = $true

        # NOTE on -MessageData hashtable keys: use LITERAL STRING keys (ESC=..., not
        # $ESC=...).  Writing `@{ $ESC=$ESC }` makes the key the VALUE of $ESC, i.e.
        # [char]27 — then $md.ESC (string-lookup "ESC") returns $null, every VT escape
        # sequence in the prefix becomes a literal "[2m" etc, and property deref of a
        # non-existent $md.ESC cascades to nulls that downstream string expansion
        # silently swallows (or surfaces as null-ref on a method like .PadRight if
        # any other lookup is chained).
        $outEvent = Register-ObjectEvent -InputObject $proc -EventName OutputDataReceived -Action {
            param($s, $e)
            if ($null -ne $e.Data) {
                $ts = Get-Date -Format "HH:mm:ss"
                $md = $Event.MessageData
                $tagStr = if ($null -ne $md.Tag) { [string]$md.Tag } else { "?" }
                if ($md.VT -and $null -ne $md.ESC) {
                    $ce = if ($md.ColorEsc) { $md.ColorEsc } else { "" }
                    $prefix = "$($md.ESC)[2m$ts$($md.ESC)[0m $($md.ESC)[1m$ce[$($tagStr.PadRight(12))]$($md.ESC)[0m"
                } else {
                    $prefix = "[$tagStr]"
                }
                Write-Host "$prefix $($e.Data)"
            }
        } -MessageData @{ Tag=$tag; ColorEsc=$colorEsc; VT=$script:HaveVT; ESC=$ESC }

        $errEvent = Register-ObjectEvent -InputObject $proc -EventName ErrorDataReceived -Action {
            param($s, $e)
            if ($null -ne $e.Data) {
                $ts = Get-Date -Format "HH:mm:ss"
                $md = $Event.MessageData
                $tagStr = if ($null -ne $md.Tag) { [string]$md.Tag } else { "?" }
                if ($md.VT -and $null -ne $md.ESC) {
                    $prefix = "$($md.ESC)[2m$ts$($md.ESC)[0m $($md.ESC)[1m$($md.ESC)[31m[$($tagStr.PadRight(12))]$($md.ESC)[0m"
                } else {
                    $prefix = "[$tagStr`:err]"
                }
                Write-Host "$prefix $($e.Data)"
            }
        } -MessageData @{ Tag=$tag; VT=$script:HaveVT; ESC=$ESC }

        $started = $false
        try {
            $started = $proc.Start()
        } catch {
            Write-Status $tag "FAIL Start() threw: $($_.Exception.Message)" "red"
            throw
        }
        if (-not $started) {
            Write-Status $tag "FAIL $($svc.FilePath) did not start (no exit code yet)" "red"
            throw "Process $tag failed to start"
        }
        try { $proc.BeginOutputReadLine() } catch {}
        try { $proc.BeginErrorReadLine()  } catch {}

        if ($null -eq $script:Running) {
            $script:Running = New-Object 'System.Collections.Generic.List[object]'
        }
        $script:Running.Add([PSCustomObject]@{
            Id         = $proc.Id
            Tag        = $tag
            Process    = $proc
            StartTime  = Get-Date
            OutEventId = if ($outEvent) { $outEvent.Id } else { $null }
            ErrEventId = if ($errEvent) { $errEvent.Id } else { $null }
        })
        Write-Status $tag "OK started PID=$($proc.Id)" "green"
    } catch {
        Write-Status $tag "CRASH Launch-Service : $($_.Exception.GetType().Name) : $($_.Exception.Message)" "red"
        if ($_.InvocationInfo) {
            Write-Host "  $(c dim)at $($_.InvocationInfo.ScriptName):$($_.InvocationInfo.ScriptLineNumber) char:$($_.InvocationInfo.OffsetInLine)$(c reset)"
        }
        throw
    }
}

# -- Infra boot (docker compose) -----------------------------------------------
function Start-Infra {
    Write-Header "INFRASTRUCTURE (docker compose)"

    # 1. Validate Docker daemon reachability first, before running compose.
    #    On Windows this probes npipe:////./pipe/dockerDesktopLinuxEngine first,
    #    and auto-launches Docker Desktop if required (with 120s poll loop).
    #    Launches by default when -Infra is used; pass -NoLaunchDocker to disable
    #    the auto-start (manual start required).
    if (-not $DryRun) {
        $daemonOk = Test-DockerDaemon -allowLaunch $(-not $NoLaunchDocker) -timeoutSec 120
        if (-not $daemonOk) {
            throw "Docker daemon is unreachable. Fix: (a) start Docker Desktop from the Start Menu, or (b) run: start-dev /infra /except web /launchdocker to auto-start it."
        }
    } else {
        Write-Status "DOCKER" "[DRY-RUN] skipping daemon check" "yellow"
    }

    Push-Location $RepoRoot
    try {
        Write-Status "DOCKER" "compose --profile infra --profile observability up -d" "cyan"
        if (-not $DryRun) {
            & docker compose --profile infra --profile observability up -d
            if ($LASTEXITCODE -ne 0) {
                Write-Status "DOCKER" "Compose failed. Diagnostic hint: try manually: docker compose --profile infra --profile observability up -d" "red"
                throw "docker compose up failed"
            }
        }
        if ($DryRun) { return }

        if (-not $NoInfraWait) {
            Write-Status "DOCKER" "Waiting for container health checks (max 90s)..." "cyan"
            $targets = @("sentinel-postgres","sentinel-redpanda","sentinel-minio","sentinel-vault","sentinel-opa","sentinel-jaeger")
            $deadline = (Get-Date).AddSeconds(90)
            while ((Get-Date) -lt $deadline) {
                $allOk = $true
                $state = & docker inspect --format '{{.Name}} {{.State.Health.Status}}' $targets 2>$null
                foreach ($t in $targets) {
                    $line = $state | Where-Object { $_ -match "/?$t\s+(.*)$" }
                    $status = if ($line) { $matches[1] } else { "unknown" }
                    if ($status -ne "healthy") { $allOk = $false; break }
                }
                if ($allOk) { Write-Status "DOCKER" "All infra containers healthy OK" "green"; return }
                $remain = [math]::Round(($deadline-(Get-Date)).TotalSeconds)
                Write-Status "DOCKER" "Waiting... ($remain`s left)" "yellow"
                Start-Sleep -Seconds 5
            }
            Write-Status "DOCKER" "Timed out; proceeding anyway - some services may retry internally." "yellow"
        }
    } finally { Pop-Location }
}

# -- MAIN ----------------------------------------------------------------------
try {
    $groups = Resolve-Groups
    Write-Host "$(c bold)$(c green)
   _____  _______ _   _ _____ _____ _   _ _____ _
  /  ___||  ___| \ | |_   _|_   _| \ | |  ___| |
  \ --. | |__ |  \| | | |   | | |  \| | |__ | |
   --.  \  __\| .   | | |   | | | .   |  __\| |
  /\__/ /| |___| |\  |_| |_  | |_| |\  | |___| |____
  \____/ \____/\_| \_/\___/  \___/\_| \_/\____/\_____/
                                                      $(c reset)"
    Write-Host "$(c dim)         Development Stack Orchestrator - $(c reset)$(c bold)SENTINEL$(c reset)"
    Write-Host ""

    Write-Status "STACK" "Groups  : $($groups -join ', ')" "cyan"
    Write-Status "STACK" "RepoRoot: $($RepoRoot.Path)" "cyan"
    if ($Infra) { $infraMsg = "YES (docker compose)" } else { $infraMsg = "NO (assumed already running)" }
    Write-Status "STACK" "Infra   : $infraMsg" "cyan"
    if ($Infra) {
        if ($NoLaunchDocker) { $ddMsg = "NO (auto-start disabled - start Docker Desktop manually)" }
        elseif ($LaunchDocker) { $ddMsg = "YES (auto-start if down, 120s wait)" }
        else { $ddMsg = "AUTO (will auto-start Docker Desktop on Windows if unreachable)" }
        Write-Status "STACK" "DDstart : $ddMsg" "cyan"
    }

    Initialize-SentinelDotEnv
    Invoke-PrereqChecks $groups
    $services = Build-ServiceTable $groups

    Write-Status "PLAN" "$($services.Count) service(s) will be started:" "cyan"
    foreach ($s in $services) {
        Write-Host "    $(c $s.Color)$($s.Tag.PadRight(14))$(c reset) $(c dim)$($s.FilePath) $($s.Args -join ' ')$(c reset)"
    }

    if ($DryRun) {
        Write-Host ""; Write-Status "DRY-RUN" "No processes launched - exiting." "yellow"; exit 0
    }

    if ($Infra) { Start-Infra }

    Write-Header "APPLICATION SERVICES"

    # Launch order: python first, then go, cctv, rust, web
    $order = @("python","go","cctv","rust","web")
    foreach ($grp in $order) {
        foreach ($s in ($services | Where-Object { $_.Group -eq $grp })) {
            Launch-Service $s
            Start-Sleep -Milliseconds 500
        }
    }

    Write-Header "RUNNING - press Ctrl+C to stop"

    $vitePort = "5173"
    $envFile = Join-Path $RepoRoot ".env"
    if (Test-Path $envFile) {
        $envContents = Get-Content $envFile -Raw
        if ($envContents -match '(?m)^\s*VITE_PORT\s*=\s*(\d+)') {
            $vitePort = $matches[1]
        }
    }
    $grafanaPort = "3000"
    $viteCollidesGrafana = ($vitePort -eq $grafanaPort)

    $ports = [ordered]@{
        "Postgres"   = "5433"
        "Timescale"  = "5434"
        "Redpanda"   = "19092 / 8089 (console)"
        "MinIO"      = "9000 / 9001 (console)"
        "Vault"      = "8200"
        "OPA"        = "8181"
        "Jaeger"     = "16686 (ui) / 4317 (otlp)"
        "Prometheus" = "9090"
        "Grafana"    = "${grafanaPort}"
        "Loki"       = "3100"
        "FaceRecog"  = "8000"
        "GeoAnalyst" = "8091"
        "AnalystAPI" = "8080"
        "Fusion"     = "8082"
        "Ledger"     = "8090"
        "Fleet"      = "8444"
        "Attest"     = "8888"
        "Policy"     = "8183"
        "Web UI"     = "${vitePort}"
    }
    Write-Host "$(c dim)  Key endpoints:$(c reset)"
    foreach ($k in $ports.Keys) {
        Write-Host "    $(c bold)$($k.PadRight(12))$(c reset) $(c cyan)$($ports[$k])$(c reset)"
    }
    Write-Host ""
    if ($viteCollidesGrafana) {
        Write-Host "$(c bold)$(c bg_red)$(c white)  COLLISION WARNING: VITE_PORT=${vitePort} conflicts with Grafana on :${grafanaPort}$(c reset)"
        Write-Host "$(c yellow)  -> Set VITE_PORT=5173 in .env to avoid EADDRINUSE; Grafana owns :3000 via docker-compose.observability$(c reset)"
    } else {
        Write-Host "$(c dim)$(c green)  ✓ VITE_PORT=${vitePort} — no collision with Grafana (:${grafanaPort})$(c reset)"
    }

    Write-Host ""
    Write-Host "$(c bold)$(c yellow) Waiting for Ctrl+C...$(c reset)"

    # Keep-alive loop - reap exited children and report
    while (-not $script:Exiting) {
        $exited = @()
        if ($null -ne $script:Running) {
            foreach ($r in $script:Running) {
                try {
                    $p = Get-Process -Id $r.Id -ErrorAction SilentlyContinue
                    if (-not $p -or $p.HasExited) { $exited += $r }
                } catch { $exited += $r }
            }
        }
        foreach ($e in $exited) {
            Write-Status $e.Tag "WARNING process exited (PID $($e.Id))" "red"
            [void]$script:Running.Remove($e)
        }
        $count = if ($null -ne $script:Running) { $script:Running.Count } else { 0 }
        if ($count -eq 0) {
            Write-Status "STACK" "No services remaining - exiting." "red"
            break
        }
        Start-Sleep -Seconds 2
    }
} finally {
    if (-not $script:Exiting) { Stop-AllChildren }
}
