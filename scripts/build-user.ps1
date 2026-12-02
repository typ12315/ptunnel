param(
  [string]$Version = "dev",
  [string]$OutDir = "dist/user"
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

New-Item -ItemType Directory -Force $OutDir | Out-Null
$env:CGO_ENABLED = "0"

$targets = @(
  @{ OS = "windows"; Arch = "amd64" },
  @{ OS = "darwin";  Arch = "arm64" },
  @{ OS = "darwin";  Arch = "amd64" },
  @{ OS = "linux";   Arch = "amd64" },
  @{ OS = "linux";   Arch = "arm64" }
)

$lines = @()
foreach ($t in $targets) {
  $env:GOOS = $t.OS
  $env:GOARCH = $t.Arch
  $ext = if ($t.OS -eq "windows") { ".exe" } else { "" }
  $name = "ptunnel-user-$($t.OS)-$($t.Arch)$ext"
  $out = Join-Path $OutDir $name
  $ldflags = "-s -w -X main.version=$Version"
  if ($t.OS -eq "windows") { $ldflags = "-H windowsgui " + $ldflags }
  go build -trimpath -ldflags $ldflags -o $out ./cmd/ptunnel-user
  $hash = (Get-FileHash -Algorithm SHA256 $out).Hash.ToLower()
  $lines += "$hash  $name"
  Write-Host "built $out"
}

$lines | Set-Content -Path (Join-Path $OutDir "checksums.txt") -Encoding ascii
Write-Host "checksums written to $OutDir/checksums.txt"