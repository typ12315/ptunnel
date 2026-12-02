# PortTunnel for Windows - per-user uninstaller.
# Usage:
#   wscript.exe uninstall.vbs
#   wscript.exe uninstall.vbs -KeepConfig
#   powershell -NoProfile -ExecutionPolicy Bypass -File uninstall.ps1
#
# Removes the tray shell, the Go sidecar, the HKCU Run entry, the Start Menu
# shortcut and the "Apps & features" entry. Configuration and logs under
# %APPDATA%\ptunnel-user are removed too unless -KeepConfig is given.

[CmdletBinding()]
param(
    [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "Programs\Ptunnel"),
    [switch]$KeepConfig,
    [switch]$Quiet
)

$ErrorActionPreference = "Stop"
$runKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
$runValue = "PortTunnel"
$uninstallKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\PortTunnel"
$startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\PortTunnel.lnk"
$configDir = Join-Path $env:APPDATA "ptunnel-user"
$shellLogDir = Join-Path $env:LOCALAPPDATA "PtunnelShell"

function Write-Step($text) { Write-Host "[*] $text" }

Write-Step "Removing PortTunnel for the current user"

foreach ($name in @("PtunnelShell", "ptunnel-user")) {
    Get-Process -Name $name -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
}
Start-Sleep -Milliseconds 600

Write-Step "Removing auto-start entry"
Remove-ItemProperty -Path $runKey -Name $runValue -ErrorAction SilentlyContinue

Write-Step "Removing Start Menu shortcut"
Remove-Item -LiteralPath $startMenu -Force -ErrorAction SilentlyContinue

Write-Step "Removing uninstall entry"
Remove-Item -Path $uninstallKey -Recurse -Force -ErrorAction SilentlyContinue

if ($KeepConfig) {
    Write-Step "Keeping configuration in $configDir"
} else {
    Write-Step "Removing configuration and logs"
    Remove-Item -LiteralPath $configDir -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $shellLogDir -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Step "Removing installation directory"
if (Test-Path -LiteralPath $InstallDir) {
    try {
        Remove-Item -LiteralPath $InstallDir -Recurse -Force
    } catch {
        Write-Warning "Could not remove $InstallDir yet: $($_.Exception.Message)"
        Write-Warning "A background command will finish the removal in a few seconds."
        # The running PowerShell/VBScript may still hold a handle inside the
        # install directory. Write a tiny cleanup script to %TEMP% so cmd can
        # remove the directory after this process exits. -WindowStyle Hidden
        # keeps the helper from flashing a console window.
        $cleanup = Join-Path $env:TEMP ("ptunnel-cleanup-" + [guid]::NewGuid().ToString("N") + ".cmd")
        $cleanupLines = @(
            "@echo off",
            "timeout /t 2 /nobreak >nul 2>&1",
            "rmdir /s /q `"$InstallDir`" >nul 2>&1",
            "del `"%~f0`" >nul 2>&1"
        )
        Set-Content -LiteralPath $cleanup -Value $cleanupLines -Encoding Default
        Start-Process -WindowStyle Hidden -WorkingDirectory $env:TEMP -FilePath "$env:SystemRoot\System32\cmd.exe" -ArgumentList @("/c", "`"$cleanup`"") | Out-Null
    }
}

Write-Step "Uninstall complete"
if (-not $Quiet) {
    Write-Host "PortTunnel has been removed."
}