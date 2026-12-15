param(
    [string]$OutDir = "dist"
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
Set-Location $Root

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "go was not found in PATH. Install Go 1.27.0 or later."
}

$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$Output = Join-Path $OutDir "mote-windows-amd64.exe"

$BuildArgs = @("build", "-trimpath", "-ldflags", "-s -w", "-o", $Output, "./cmd/mote")

Write-Host "Building $Output (GOOS=windows GOARCH=amd64 CGO_ENABLED=0)"
& go @BuildArgs
if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
}

Write-Host "Built $Output"
