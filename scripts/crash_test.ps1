<#
.SYNOPSIS
  Durability + exactly-once-across-crash test (Windows / PowerShell).

  Proves two things the brief cares about most:
    1. DURABILITY: every credit that was acknowledged before a hard kill
       (Stop-Process -Force, the Windows equivalent of kill -9) is still present
       after restart.
    2. EXACTLY-ONCE ON RETRY: re-sending the very same idempotent requests after
       the crash does NOT double-apply them.

  Run from the repo root:  pwsh ./scripts/crash_test.ps1
#>

$ErrorActionPreference = "Stop"
$port = 8085
$base = "http://127.0.0.1:$port"
$root = Split-Path -Parent $PSScriptRoot
$bin  = Join-Path $root "bin\server.exe"
$dbDir = Join-Path $env:TEMP ("cobalt-crash-" + [guid]::NewGuid().ToString("N"))
$dbPath = Join-Path $dbDir "economy.db"
New-Item -ItemType Directory -Force -Path $dbDir | Out-Null

function Start-Server {
    $env:ADDR = ":$port"
    $env:DB_PATH = $dbPath
    $p = Start-Process -FilePath $bin -PassThru -WindowStyle Hidden
    # Wait for readiness.
    for ($i = 0; $i -lt 50; $i++) {
        try { Invoke-RestMethod "$base/healthz" -TimeoutSec 2 | Out-Null; return $p } catch { Start-Sleep -Milliseconds 100 }
    }
    throw "server did not become ready"
}

function Credit($player, $key, $amount) {
    $headers = @{ "Idempotency-Key" = $key }
    $body = @{ amount = $amount; reason = "battle" } | ConvertTo-Json
    return Invoke-RestMethod "$base/v1/wallets/$player/credit" -Method Post -Headers $headers -Body $body -ContentType "application/json"
}

function Get-Balance($player) {
    return (Invoke-RestMethod "$base/v1/wallets/$player" -Method Get).balance
}

function Fail($msg) { Write-Host "FAIL: $msg" -ForegroundColor Red; exit 1 }

Write-Host "Building server..." -ForegroundColor Cyan
Push-Location $root
go build -o $bin ./cmd/server
Pop-Location

try {
    Write-Host "[1] start server, credit 100 acked operations" -ForegroundColor Cyan
    $proc = Start-Server
    for ($i = 1; $i -le 100; $i++) { Credit "p1" "k$i" 1 | Out-Null }
    $before = Get-Balance "p1"
    if ($before -ne 100) { Fail "balance before crash = $before, want 100" }

    Write-Host "[2] HARD KILL (kill -9 equivalent)" -ForegroundColor Cyan
    Stop-Process -Id $proc.Id -Force
    $proc.WaitForExit()

    Write-Host "[3] restart, assert committed state survived the kill" -ForegroundColor Cyan
    $proc = Start-Server
    $after = Get-Balance "p1"
    if ($after -ne 100) { Fail "balance after restart = $after, want 100 (durability lost!)" }
    Write-Host "    durability OK: balance still 100 after kill -9" -ForegroundColor Green

    Write-Host "[4] retry the SAME 100 keys + 100 new ones" -ForegroundColor Cyan
    for ($i = 1; $i -le 200; $i++) { Credit "p1" "k$i" 1 | Out-Null }
    $final = Get-Balance "p1"
    if ($final -ne 200) { Fail "final balance = $final, want 200 (exactly-once violated!)" }
    Write-Host "    exactly-once OK: retried keys did not double-credit (balance=200)" -ForegroundColor Green

    Write-Host "PASS: durability + exactly-once across a hard crash" -ForegroundColor Green
}
finally {
    if ($proc -and -not $proc.HasExited) { Stop-Process -Id $proc.Id -Force }
    Remove-Item -Recurse -Force $dbDir -ErrorAction SilentlyContinue
}
