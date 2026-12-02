# Windows 用户端构建脚本：编译 Go sidecar 与 C# 托盘外壳，打包 zip；
# MSI 为可选步骤（需要 WiX，-MSI 才会执行，默认跳过以免联网下载阻塞）。
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1 -Version 0.5.1 -MSI

param(
    [string]$Version = "0.5.1",
    [switch]$MSI,
    [switch]$SkipMSI
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$out = Join-Path $root "dist\windows"
$shellDir = Join-Path $root "desktop\windows\PtunnelShell"
New-Item -ItemType Directory -Path $out -Force | Out-Null

Write-Host "[1/5] 构建 ptunnel-user.exe (windows/amd64)"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
Push-Location $root
try {
    go build -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path $out "ptunnel-user.exe") ./cmd/ptunnel-user
} finally {
    Pop-Location
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

Write-Host "[2/5] 编译 C# 托盘外壳"
$csc = Join-Path $env:WINDIR "Microsoft.NET\Framework64\v4.0.30319\csc.exe"
if (-not (Test-Path $csc)) {
    throw "未找到 .NET Framework 编译器：$csc"
}
$sources = Get-ChildItem -Path $shellDir -Filter *.cs | ForEach-Object { $_.FullName }
$refs = @(
    "System.dll",
    "System.Core.dll",
    "System.Windows.Forms.dll",
    "System.Drawing.dll"
) | ForEach-Object { "/reference:" + $_ }
$manifestPath = Join-Path $shellDir "app.manifest"
$outExe = Join-Path $out "PtunnelShell.exe"
$args = @(
    "/nologo",
    "/target:winexe",
    "/langversion:5",
    "/optimize+",
    "/win32manifest:`"$manifestPath`"",
    "/out:`"$outExe`""
) + $refs + $sources
& $csc $args
if ($LASTEXITCODE -ne 0) {
    throw "C# 编译失败，退出码 $LASTEXITCODE"
}

Write-Host "[3/5] 复制安装与卸载脚本"
$installerDir = Join-Path $root "desktop\windows\installer"
foreach ($name in @("install.ps1", "install.cmd", "uninstall.ps1", "uninstall.cmd", "README.txt")) {
    $src = Join-Path $installerDir $name
    if (-not (Test-Path $src)) { throw "缺少安装脚本：$src" }
    Copy-Item -LiteralPath $src -Destination (Join-Path $out $name) -Force
}

Write-Host "[4/5] 生成校验和"
$sums = Join-Path $out "SHA256SUMS.txt"
$zip = Join-Path $out "PortTunnel-$Version-windows-x64.zip"
Remove-Item $sums -ErrorAction SilentlyContinue
Remove-Item $zip -Force -ErrorAction SilentlyContinue
Get-ChildItem $out -File | Where-Object { $_.Name -ne "SHA256SUMS.txt" -and $_.Extension -notin @(".zip", ".msi", ".wixpdb") } | ForEach-Object {
    $hash = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$hash  $($_.Name)" | Out-File -FilePath $sums -Append -Encoding ascii
}

Write-Host "[5/5] 打包 zip"
$zipFiles = @(
    "PtunnelShell.exe",
    "ptunnel-user.exe",
    "install.ps1",
    "install.cmd",
    "uninstall.ps1",
    "uninstall.cmd",
    "README.txt",
    "SHA256SUMS.txt"
) | ForEach-Object { Join-Path $out $_ }
Compress-Archive -Path $zipFiles -DestinationPath $zip -Force
Write-Host "分发包：$zip"

if ($MSI -and -not $SkipMSI) {
    Write-Host "附加：生成 MSI（需要 WiX）"
    & (Join-Path $root "scripts\build-windows-msi.ps1") -Version $Version -InputDir $out
} else {
    Write-Host "已跳过 MSI（需要时显式加 -MSI）"
}

Write-Host "完成：$out"