[CmdletBinding()]
param(
    [int]$PresenceTtlSeconds = 35,
    [string]$ComposeFile = "deploy/docker-compose.yml"
)

$ErrorActionPreference = "Stop"

if ($env:GOIM_ALLOW_FAULT_TEST -ne "1") {
    Write-Host "Fault test is intentionally disabled. Set GOIM_ALLOW_FAULT_TEST=1 only against a disposable integration Compose project."
    Write-Host "This script stops gateway-2 and pauses Kafka; it never runs against production by default."
    exit 0
}

if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    throw "docker is required for the fault test"
}
if (-not (Test-Path $ComposeFile)) {
    throw "Compose file not found: $ComposeFile"
}
if ([string]::IsNullOrWhiteSpace($env:GOIM_FAULT_ASSERT_COMMAND)) {
    throw "Set GOIM_FAULT_ASSERT_COMMAND to the command that proves ordered sync completed after recovery."
}
if ([string]::IsNullOrWhiteSpace($env:GOIM_FAULT_SEND_COMMAND)) {
    throw "Set GOIM_FAULT_SEND_COMMAND to a command that creates and verifies persisted messages while Kafka is paused; it must fail if no messages were produced."
}

function Invoke-Compose([string[]]$Arguments) {
    & docker compose -f $ComposeFile --profile integration @Arguments
    if ($LASTEXITCODE -ne 0) { throw "docker compose failed: $Arguments" }
}

Write-Host "Stopping gateway-2 so its presence key expires..."
Invoke-Compose @("stop", "gateway-2")
Start-Sleep -Seconds $PresenceTtlSeconds
Write-Host "Restarting gateway-2..."
Invoke-Compose @("start", "gateway-2")

Write-Host "Pausing Kafka while the supplied producer creates messages..."
Invoke-Compose @("pause", "kafka")
try {
    $global:LASTEXITCODE = 0
    Invoke-Expression $env:GOIM_FAULT_SEND_COMMAND
    if ($LASTEXITCODE -ne 0) { throw "GOIM_FAULT_SEND_COMMAND failed" }
} finally {
    Invoke-Compose @("unpause", "kafka")
}

Write-Host "Asserting recovery and ordered sync..."
$global:LASTEXITCODE = 0
Invoke-Expression $env:GOIM_FAULT_ASSERT_COMMAND
if ($LASTEXITCODE -ne 0) { throw "GOIM_FAULT_ASSERT_COMMAND failed; sync did not complete" }
Write-Host "Fault demonstration passed."
