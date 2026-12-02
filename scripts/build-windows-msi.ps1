# 生成 per-user MSI；首次运行会自动下载 WiX v3.14 二进制到本地缓存。
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build-windows-msi.ps1 -Version 0.5.1 -InputDir dist\windows

param(
    [string]$Version = "0.5.1",
    [string]$InputDir = "dist\windows",
    [string]$OutFile = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
if ([IO.Path]::IsPathRooted($InputDir)) { $inputPath = $InputDir } else { $inputPath = Join-Path $root $InputDir }
if (-not (Test-Path (Join-Path $inputPath "PtunnelShell.exe"))) {
    throw "缺少 PtunnelShell.exe，请先运行 build-windows-desktop.ps1：$inputPath"
}
if (-not (Test-Path (Join-Path $inputPath "ptunnel-user.exe"))) {
    throw "缺少 ptunnel-user.exe，请先运行 build-windows-desktop.ps1：$inputPath"
}
if ($OutFile -eq "") {
    $OutFile = Join-Path $inputPath ("PortTunnel-" + $Version + "-x64.msi")
}

$wixVersion = "3.14.1"
$cache = Join-Path $env:LOCALAPPDATA "PtunnelBuild"
$wixDir = Join-Path $cache ("wix" + $wixVersion)
$candle = Join-Path $wixDir "candle.exe"
$light = Join-Path $wixDir "light.exe"

if (-not (Test-Path $candle)) {
    Write-Host "获取 WiX $wixVersion ..."
    New-Item -ItemType Directory -Path $cache -Force | Out-Null
    $nupkg = Join-Path $cache ("wix." + $wixVersion + ".nupkg")
    $extract = Join-Path $cache ("wix" + $wixVersion + "-extract")
    if (-not (Test-Path $nupkg)) {
        # NuGet 的 CDN 通常比 GitHub Releases 快很多；失败再回退官方二进制 zip。
        try {
            Invoke-WebRequest -Uri ("https://api.nuget.org/v3-flatcontainer/wix/" + $wixVersion + "/wix." + $wixVersion + ".nupkg") -OutFile $nupkg -UseBasicParsing
        } catch {
            Write-Warning "NuGet 下载失败，回退 GitHub：$($_.Exception.Message)"
            $zip = Join-Path $cache "wix314-binaries.zip"
            if (-not (Test-Path $zip)) {
                Invoke-WebRequest -Uri "https://github.com/wixtoolset/wix3/releases/download/wix3141rtm/wix314-binaries.zip" -OutFile $zip -UseBasicParsing
            }
            Copy-Item $zip $nupkg -Force
        }
    }
    if (Test-Path $extract) { Remove-Item $extract -Recurse -Force }
    $asZip = Join-Path $cache "wix-download.zip"
    Copy-Item $nupkg $asZip -Force
    Expand-Archive -Path $asZip -DestinationPath $extract -Force
    $toolsDir = Join-Path $extract "tools"
    if (-not (Test-Path $toolsDir)) { $toolsDir = $extract }
    New-Item -ItemType Directory -Path $wixDir -Force | Out-Null
    Copy-Item (Join-Path $toolsDir "*") $wixDir -Recurse -Force
}
if (-not (Test-Path $candle)) {
    throw "WiX 安装失败：$candle 不存在"
}

$objDir = Join-Path $cache "obj"
New-Item -ItemType Directory -Path $objDir -Force | Out-Null
$wxs = Join-Path $root "desktop\windows\installer\Ptunnel.wxs"
$wixobj = Join-Path $objDir "Ptunnel.wixobj"

Write-Host "编译 WiX 源文件"
& $candle -nologo -arch x64 "-dVersion=$Version" "-dInputDir=$inputPath" -out $wixobj $wxs
if ($LASTEXITCODE -ne 0) {
    throw "candle 失败，退出码 $LASTEXITCODE"
}

Write-Host "链接 MSI"
& $light -nologo -out $OutFile $wixobj
if ($LASTEXITCODE -ne 0) {
    throw "light 失败，退出码 $LASTEXITCODE"
}

Write-Host "已生成：$OutFile"
$wixpdb = [IO.Path]::ChangeExtension($OutFile, ".wixpdb")
Remove-Item -LiteralPath $wixpdb -Force -ErrorAction SilentlyContinue