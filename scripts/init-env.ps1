#Requires -Version 5.1
<#
.SYNOPSIS
  Standalone .env generator for SENTINEL local development.
  Calls the same Initialize-SentinelDotEnv routine as dev-start.ps1.

.PARAMETER Force
  If .env already exists, DELETE it and regenerate from scratch.
  Use when docker-compose :? aborts due to stale placeholder values.

.EXAMPLE
  powershell -File scripts\init-env.ps1           # creates if missing, validates if present
  powershell -File scripts\init-env.ps1 -Force    # regenerate all secrets (take care!)
#>
[CmdletBinding()]
param(
    [switch]$Force
)
$ErrorActionPreference = "Stop"
$ScriptRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Resolve-Path (Join-Path $ScriptRoot "..")
$envFile  = Join-Path $RepoRoot ".env"

# Re-use the same crypto + generation logic that lives in dev-start.ps1 by dot-sourcing
# only the environment-init function definitions.
$initBlock = @'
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
'@
. ([scriptblock]::Create($initBlock))

# -- Colour helpers (minimal) --------------------------------------------------
$ESC = [char]27
$C = @{
    bold  = "$ESC[1m";   reset = "$ESC[0m"
    dim   = "$ESC[2m";   green = "$ESC[32m"
    red   = "$ESC[31m";  yellow = "$ESC[33m"
    cyan  = "$ESC[36m";  bg_red = "$ESC[41m"
}
function Msg([string]$tag, [string]$msg, [string]$col="white") {
    $c = if ($C.ContainsKey($col)) { $C[$col] } else { "" }
    $ts = Get-Date -Format "HH:mm:ss"
    Write-Host "$($C.dim)$ts$($C.reset) $($C.bold)$c[$($tag.PadRight(12))]$($C.reset) $msg"
}

Write-Host ""
Write-Host "$($C.bold)$($C.cyan)=== SENTINEL .env Initializer ===$($C.reset)"
Write-Host "Repo: $($RepoRoot.Path)"
Write-Host ""

if ($Force -and (Test-Path $envFile)) {
    Msg "ENV" "-Force set: removing existing .env for full regeneration..." "yellow"
    Remove-Item $envFile -Force
    Start-Sleep -Milliseconds 100
}

$exists = Test-Path $envFile
if ($exists) {
    $contents = Get-Content $envFile -Raw
    $ok = $true
    if ($contents -notmatch '(?m)^\s*VAULT_DEV_TOKEN\s*=\s*(.+)$') {
        Msg "ENV" "Required VAULT_DEV_TOKEN is MISSING in .env" "red"; $ok = $false
    } else {
        $v = $matches[1] -replace '^"(.*)"$','$1' -replace "^'(.*)'$",'$1'
        if ([string]::IsNullOrWhiteSpace($v) -or $v.StartsWith("your_")) {
            Msg "ENV" "VAULT_DEV_TOKEN is still placeholder '$v' - docker compose :? will abort." "red"; $ok = $false
        }
    }
    if ($ok) {
        Msg "ENV" ".env exists and passes required-variable checks. Use -Force to regenerate." "green"
    } else {
        Msg "ENV" "Run:  init-env.cmd /force  to regenerate with secure dev defaults." "yellow"
        exit 1
    }
    exit 0
}

# -- Fresh generate ------------------------------------------------------------
Msg "ENV" ".env missing - generating secure DEV-only defaults..." "yellow"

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
    "# -- CORS (Python face-recognition / FastAPI) --"
    "#    Both localhost:5173 and 127.0.0.1:5173 are distinct browser origins;"
    "#    listing both avoids CORS block if login URL ever bypasses the Vite proxy."
    "ALLOWED_ORIGINS=http://localhost:5173,http://127.0.0.1:5173,http://localhost:8080,http://127.0.0.1:8080"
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
Msg "ENV" "Wrote: $envFile" "green"

# Summary
Write-Host ""
Write-Host "$($C.bold)Generated secrets (DEV ONLY - never commit):$($C.reset)"
Write-Host "  $($C.cyan)Postgres  $($C.reset)sentinel : $($C.dim)$pgPass$($C.reset)"
Write-Host "  $($C.cyan)Vault dev $($C.reset)token   : $($C.dim)$vaultToken$($C.reset)"
Write-Host "  $($C.cyan)MinIO     $($C.reset)sentinel_minio : $($C.dim)$minioPass$($C.reset)"
Write-Host "  $($C.cyan)Grafana   $($C.reset)sentinel_admin : $($C.dim)$grafanaPass$($C.reset)"
Write-Host "  $($C.cyan)JWT key   $($C.dim)$jwtKey$($C.reset)"
Write-Host ""
Write-Host "$($C.bg_red)$($C.bold) CRYPTO-ALERT $($C.reset) $($C.bold).env contains local dev secrets - do NOT push to git.$($C.reset)"
Write-Host "$($C.bold)Production rule: override every secret at runtime via Vault / K8s - never build-time bake.$($C.reset)"
Write-Host ""
exit 0
