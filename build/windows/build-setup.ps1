#requires -Version 7.4
param(
    [Parameter(Mandatory)][string]$ReleaseZip,
    [Parameter(Mandatory)][Alias('Checksums')][string]$Sha256Sums,
    [string]$NsisZip,
    [switch]$DisableUpgrade = $true,
    [string]$SevenZip = '7z.exe',
    [string]$OutputDirectory = (Join-Path $PSScriptRoot '../../dist')
)

$ErrorActionPreference = 'Stop'
$version = (Get-Content -Raw -LiteralPath "$PSScriptRoot/../../wails.json" | ConvertFrom-Json).info.productVersion
if ($version -isnot [string] -or $version -cnotmatch '\A(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}\z' -or
    ($version.Split('.') | Where-Object { [double]$_ -gt 65535 })) {
    throw '产品版本必须是适用于 Windows PE 的 major.minor.patch'
}
$name = "Sidexis-$version-windows-amd64"
if ([IO.Path]::GetFileName($ReleaseZip) -cne "$name.zip") { throw "需要 $name.zip" }
$lines = @(Get-Content -LiteralPath $Sha256Sums)
function Get-ExpectedHash([string]$FileName) {
    $pattern = '^([0-9A-Fa-f]{64}) [ *]' + [regex]::Escape($FileName) + '$'
    $entries = @($lines -cmatch $pattern)
    if ($entries.Count -ne 1) { throw "校验清单必须且只能包含一项: $FileName" }
    $entries[0].Substring(0, 64)
}
function Assert-FileHash([string]$Path, [string]$Expected) {
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Expected) {
        throw "SHA256 不匹配，已停止构建。$Path"
    }
}

$work = [IO.Directory]::CreateTempSubdirectory('sidexis-setup-').FullName
try {
    $exeHash = Get-ExpectedHash 'sidexis.exe'
    Assert-FileHash $ReleaseZip (Get-ExpectedHash "$name.zip")
    $payload = Join-Path $work 'sidexis.exe'
    $archive = [IO.Compression.ZipFile]::OpenRead((Resolve-Path -LiteralPath $ReleaseZip).Path)
    try {
        if ($archive.Entries.Count -ne 1 -or $archive.Entries[0].FullName -cne 'sidexis.exe') {
            throw '便携 ZIP 根目录只应包含 sidexis.exe'
        }
        [IO.Compression.ZipFileExtensions]::ExtractToFile($archive.Entries[0], $payload)
    } finally { $archive.Dispose() }
    Assert-FileHash $payload $exeHash
    if ((Get-Item $payload).VersionInfo.ProductVersion -notin @($version, "$version.0")) { throw '主程序 PE 版本不符' }
    Assert-FileHash "$PSScriptRoot/icon.ico" '045e41c429c657dd0f916d1c7604c15e4738fe1ceb788bf25a54516a0f25efd6'

    if (!$NsisZip) {
        $NsisZip = Join-Path $work 'nsis-3.13.zip'
        Invoke-WebRequest 'https://downloads.sourceforge.net/project/nsis/NSIS%203/3.13/nsis-3.13.zip' -UserAgent 'Wget/1.21.4' -OutFile $NsisZip
    }
    Assert-FileHash $NsisZip 'ba63dffc4410ee89193e1cb5a41989991bd77c61068da17e3156d136b7b0b3d8'
    [IO.Compression.ZipFile]::ExtractToDirectory((Resolve-Path -LiteralPath $NsisZip).Path, $work)
    $setup = Join-Path $work "$name-Setup.exe"
    $defines = @("/DVERSION=$version")
    if (!$DisableUpgrade) { throw '此版本不支持跨版本覆盖，请先卸载旧版并保留配置。' }
    & "$work/nsis-3.13/makensis.exe" /NOCONFIG /INPUTCHARSET UTF8 /WX /V3 @defines "/DPAYLOAD=$payload" "/DOUTPUT=$setup" "$PSScriptRoot/setup.nsi"
    if ($LASTEXITCODE) { throw "NSIS 构建失败，退出码 $LASTEXITCODE" }
    & $SevenZip e -r -y "-o$work/verify" $setup sidexis.exe
    if ($LASTEXITCODE) { throw "无法核验安装包内容: $LASTEXITCODE" }
    Assert-FileHash "$work/verify/sidexis.exe" $exeHash
    $out = (New-Item -ItemType Directory -Path $OutputDirectory -Force).FullName
    $target = Join-Path $out "$name-Setup.exe"
    Copy-Item -LiteralPath $setup -Destination $target -Force
    $hash = (Get-FileHash -LiteralPath $setup).Hash.ToLowerInvariant()
    Assert-FileHash $target $hash
    "$hash  $name-Setup.exe" | Set-Content -LiteralPath "$target.sha256" -Encoding ascii
    Get-Item -LiteralPath $target, "$target.sha256"
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force
}
