# Build the board, put it on PATH, and wire every detected MCP client.
# Override the destination with $env:OB_BIN_DIR; extra arguments go to `ob install`.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$bin = if ($env:OB_BIN_DIR) { $env:OB_BIN_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\ob" }
New-Item -ItemType Directory -Force -Path $bin | Out-Null
Push-Location $root
try {
  go build -o (Join-Path $bin "ob.exe") ./cmd/ob
} finally {
  Pop-Location
}
Write-Host "built $bin\ob.exe"
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$bin*") {
  Write-Host "note: add this folder to your user PATH: $bin"
  Write-Host "  Settings > System > About > Advanced system settings > Environment Variables"
}
& (Join-Path $bin "ob.exe") install @args
