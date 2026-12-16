# Haven R3 real-device verification kit (test only). See README.md.
# Run from a normal (not administrator) PowerShell window:
#   powershell -NoProfile -ExecutionPolicy Bypass -File .\run-windows.ps1 --package <path to NativeCage-...-setup-unsigned.exe> [more options]
# All options are passed to kit.mjs unchanged. Exit code: 0 PASS, 1 FAIL or ERROR, 2 stopped before testing, 3 incomplete.
$ErrorActionPreference = 'Stop'
if (-not (Get-Command node -ErrorAction SilentlyContinue)) {
  Write-Host 'Node.js was not found. Install Node.js 20 or newer (22 LTS recommended) from https://nodejs.org and open a new PowerShell window.'
  exit 2
}
$major = [int](& node -p "process.versions.node.split('.')[0]")
if ($major -lt 20) {
  Write-Host "Node.js $major is too old. Install Node.js 20 or newer (22 LTS recommended)."
  exit 2
}
& node (Join-Path $PSScriptRoot 'kit.mjs') @args
exit $LASTEXITCODE
