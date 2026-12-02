# Windows 用户端构建脚本：编译 Go sidecar 与 C# 托盘外壳，打包 zip；
# MSI 为可选步骤（需要 WiX，-MSI 才会执行，默认跳过以免联网下载阻塞）。
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1 -Version 0.5.1 -MSI

param(
    [string]$Version = "0.5.1",
    [string]$WebView2Version = "1.0.4370.26",
    [switch]$MSI,
    [switch]$SkipMSI
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$out = Join-Path $root "dist\windows"
$shellDir = Join-Path $root "desktop\windows\PtunnelShell"
# Start from a clean output directory so removed files (for example the old
# .cmd launchers) never end up in SHA256SUMS.txt or the zip.
if (Test-Path -LiteralPath $out) {
    Remove-Item -LiteralPath $out -Recurse -Force
}
New-Item -ItemType Directory -Path $out -Force | Out-Null

Write-Host "[1/6] 构建 ptunnel-user.exe (windows/amd64)"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
Push-Location $root
try {
    # -H windowsgui keeps the Go engine in the GUI subsystem. Together with the
    # shell's CreateNoWindow flag this guarantees no console window ever flashes.
    go build -trimpath -ldflags "-H windowsgui -s -w -X main.version=$Version" -o (Join-Path $out "ptunnel-user.exe") ./cmd/ptunnel-user
} finally {
    Pop-Location
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

Write-Host "[2/6] 准备 WebView2 SDK $WebView2Version"
$wv2Cache = Join-Path $env:LOCALAPPDATA "PtunnelBuild"
New-Item -ItemType Directory -Path $wv2Cache -Force | Out-Null
$wv2Pkg = Join-Path $wv2Cache "microsoft.web.webview2.$WebView2Version.nupkg"
if (-not (Test-Path -LiteralPath $wv2Pkg)) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $wv2Url = "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/$WebView2Version/microsoft.web.webview2.$WebView2Version.nupkg"
    Write-Host "下载 $wv2Url"
    Invoke-WebRequest -Uri $wv2Url -OutFile $wv2Pkg
}
$wv2Dir = Join-Path $wv2Cache "webview2.$WebView2Version"
$wv2CoreDll = Join-Path $wv2Dir "lib\net462\Microsoft.Web.WebView2.Core.dll"
if (-not (Test-Path -LiteralPath $wv2CoreDll)) {
    $wv2Zip = Join-Path $wv2Cache "webview2.$WebView2Version.zip"
    Copy-Item -LiteralPath $wv2Pkg -Destination $wv2Zip -Force
    if (Test-Path -LiteralPath $wv2Dir) {
        Remove-Item -LiteralPath $wv2Dir -Recurse -Force
    }
    Expand-Archive -LiteralPath $wv2Zip -DestinationPath $wv2Dir -Force
}
$wv2WinFormsDll = Join-Path $wv2Dir "lib\net462\Microsoft.Web.WebView2.WinForms.dll"
$wv2LoaderDll = Join-Path $wv2Dir "runtimes\win-x64\native\WebView2Loader.dll"
foreach ($path in @($wv2CoreDll, $wv2WinFormsDll, $wv2LoaderDll)) {
    if (-not (Test-Path -LiteralPath $path)) {
        throw "WebView2 SDK 文件缺失：$path"
    }
}

Write-Host "[3/6] 编译 C# 托盘外壳"
$csc = Join-Path $env:WINDIR "Microsoft.NET\Framework64\v4.0.30319\csc.exe"
if (-not (Test-Path $csc)) {
    throw "未找到 .NET Framework 编译器：$csc"
}
$sources = Get-ChildItem -Path $shellDir -Filter *.cs | ForEach-Object { $_.FullName }
$refs = @(
    "System.dll",
    "System.Core.dll",
    "System.Windows.Forms.dll",
    "System.Drawing.dll",
    "System.Net.Http.dll"
) | ForEach-Object { "/reference:" + $_ }
$wv2Refs = @($wv2CoreDll, $wv2WinFormsDll) | ForEach-Object { "/reference:`"$_`"" }
$refs += $wv2Refs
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

foreach ($path in @($wv2CoreDll, $wv2WinFormsDll, $wv2LoaderDll)) {
    Copy-Item -LiteralPath $path -Destination (Join-Path $out (Split-Path -Leaf $path)) -Force
}

Write-Host "[4/6] 复制安装与卸载脚本"
$installerDir = Join-Path $root "desktop\windows\installer"
foreach ($name in @("install.vbs", "install.ps1", "uninstall.vbs", "uninstall.ps1", "README.txt")) {
    $src = Join-Path $installerDir $name
    if (-not (Test-Path $src)) { throw "缺少安装脚本：$src" }
    Copy-Item -LiteralPath $src -Destination (Join-Path $out $name) -Force
}

Write-Host "[5/6] 生成校验和"
$sums = Join-Path $out "SHA256SUMS.txt"
$zip = Join-Path $out "PortTunnel-$Version-windows-x64.zip"
Remove-Item $sums -ErrorAction SilentlyContinue
Remove-Item $zip -Force -ErrorAction SilentlyContinue
Get-ChildItem $out -File | Where-Object { $_.Name -ne "SHA256SUMS.txt" -and $_.Extension -notin @(".zip", ".msi", ".wixpdb") } | ForEach-Object {
    $hash = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$hash  $($_.Name)" | Out-File -FilePath $sums -Append -Encoding ascii
}

Write-Host "[6/6] 打包 zip"
$zipFiles = @(
    "PtunnelShell.exe",
    "ptunnel-user.exe",
    "Microsoft.Web.WebView2.Core.dll",
    "Microsoft.Web.WebView2.WinForms.dll",
    "WebView2Loader.dll",
    "install.vbs",
    "install.ps1",
    "uninstall.vbs",
    "uninstall.ps1",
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

