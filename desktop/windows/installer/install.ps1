# PortTunnel for Windows - per-user installer (no admin required).
# Usage:
#   wscript.exe install.vbs
#   wscript.exe install.vbs -NoAutoStart -NoLaunch
#   powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1
#
# Installs into %LOCALAPPDATA%\Programs\Ptunnel, creates a Start Menu shortcut,
# registers the tray shell in HKCU Run (unless -NoAutoStart) and adds an entry
# to "Apps & features" for the current user.

[CmdletBinding()]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "Programs\Ptunnel"),
    [switch]$NoAutoStart,
    [switch]$NoLaunch,
    [switch]$SkipVerify
)

$ErrorActionPreference = "Stop"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$shellExe = Join-Path $InstallDir "PtunnelShell.exe"
$sidecarExe = Join-Path $InstallDir "ptunnel-user.exe"
$runKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
$runValue = "PortTunnel"
$uninstallKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\PortTunnel"
$startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\PortTunnel.lnk"

function Write-Step($text) { Write-Host "[*] $text" }

function Test-SourceFile($name) {
    $path = Join-Path $here $name
    if (-not (Test-Path -LiteralPath $path)) {
        throw "Missing file next to install.ps1: $name"
    }
    return $path
}

function Assert-Checksum($name) {
    if ($SkipVerify) { return }
    $sumsPath = Join-Path $here "SHA256SUMS.txt"
    if (-not (Test-Path -LiteralPath $sumsPath)) {
        Write-Warning "SHA256SUMS.txt not found, skipping integrity check."
        return
    }
    $expected = $null
    foreach ($line in Get-Content -LiteralPath $sumsPath) {
        if ($line -match '^([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
            if ($matches[2].Trim() -eq $name) { $expected = $matches[1].ToLower() }
        }
    }
    if ($null -eq $expected) {
        Write-Warning "No checksum listed for $name, skipping integrity check."
        return
    }
    $actual = (Get-FileHash -LiteralPath (Join-Path $here $name) -Algorithm SHA256).Hash.ToLower()
    if ($actual -ne $expected) {
        throw "Checksum mismatch for ${name}: expected $expected, got $actual"
    }
    Write-Step "Verified $name"
}

function Stop-RunningProcesses {
    foreach ($name in @("PtunnelShell", "ptunnel-user")) {
        Get-Process -Name $name -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    }
    Start-Sleep -Milliseconds 600
}

Write-Step "Source: $here"
Write-Step "Target: $InstallDir"

$webViewFiles = @(
    "Microsoft.Web.WebView2.Core.dll",
    "Microsoft.Web.WebView2.WinForms.dll",
    "WebView2Loader.dll"
)
$requiredFiles = @("PtunnelShell.exe", "ptunnel-user.exe") + $webViewFiles
foreach ($name in $requiredFiles) {
    Test-SourceFile $name | Out-Null
    Assert-Checksum $name
}

Write-Step "Stopping running PortTunnel processes"
Stop-RunningProcesses

New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
Copy-Item -LiteralPath (Join-Path $here "PtunnelShell.exe") -Destination $shellExe -Force
Copy-Item -LiteralPath (Join-Path $here "ptunnel-user.exe") -Destination $sidecarExe -Force
foreach ($name in $webViewFiles) {
    Copy-Item -LiteralPath (Join-Path $here $name) -Destination (Join-Path $InstallDir $name) -Force
}

$readme = Join-Path $here "README.txt"
if (Test-Path -LiteralPath $readme) {
    Copy-Item -LiteralPath $readme -Destination (Join-Path $InstallDir "README.txt") -Force
}
foreach ($scriptName in @("uninstall.ps1", "uninstall.vbs")) {
    $scriptPath = Join-Path $here $scriptName
    if (Test-Path -LiteralPath $scriptPath) {
        Copy-Item -LiteralPath $scriptPath -Destination (Join-Path $InstallDir $scriptName) -Force
    }
}

Write-Step "Creating Start Menu shortcut"
$wsh = New-Object -ComObject WScript.Shell
$shortcut = $wsh.CreateShortcut($startMenu)
$shortcut.TargetPath = $shellExe
$shortcut.Arguments = "-tray"
$shortcut.WorkingDirectory = $InstallDir
$shortcut.IconLocation = "$shellExe,0"
$shortcut.Description = "PortTunnel"
$shortcut.Save()

if ($NoAutoStart) {
    Write-Step "Auto-start requested off, removing existing Run entry"
    Remove-ItemProperty -Path $runKey -Name $runValue -ErrorAction SilentlyContinue
} else {
    Write-Step "Registering auto-start (HKCU Run)"
    if (-not (Test-Path -LiteralPath $runKey)) {
        New-Item -Path $runKey -Force | Out-Null
    }
    Set-ItemProperty -Path $runKey -Name $runValue -Value "`"$shellExe`" -tray"
}

Write-Step "Registering uninstall entry"
New-Item -Path $uninstallKey -Force | Out-Null
# Use the silent VBS launcher so the Windows "Apps & features" entry does not
# open a PowerShell console window.
$uninstallString = "wscript.exe //B `"$InstallDir\uninstall.vbs`""
$quietUninstallString = "$uninstallString -Quiet"
$version = (Get-Item -LiteralPath $shellExe).VersionInfo.FileVersion
Set-ItemProperty -Path $uninstallKey -Name "DisplayName" -Value "PortTunnel"
Set-ItemProperty -Path $uninstallKey -Name "DisplayVersion" -Value $version
Set-ItemProperty -Path $uninstallKey -Name "Publisher" -Value "PortTunnel"
Set-ItemProperty -Path $uninstallKey -Name "InstallLocation" -Value $InstallDir
Set-ItemProperty -Path $uninstallKey -Name "DisplayIcon" -Value $shellExe
Set-ItemProperty -Path $uninstallKey -Name "UninstallString" -Value $uninstallString
Set-ItemProperty -Path $uninstallKey -Name "QuietUninstallString" -Value $quietUninstallString
Set-ItemProperty -Path $uninstallKey -Name "NoModify" -Value 1 -Type DWord
Set-ItemProperty -Path $uninstallKey -Name "NoRepair" -Value 1 -Type DWord

if ($NoLaunch) {
    Write-Step "Install complete, not launching (-NoLaunch)"
} else {
    Write-Step "Launching PortTunnel"
    Start-Process -FilePath $shellExe -ArgumentList "-tray"
    Write-Step "Install complete"
}