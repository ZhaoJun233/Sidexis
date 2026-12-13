#requires -Version 7.0
# 仓库根目录执行 pwsh -NoProfile -File build/windows/build-setup.ps1，或传入已下载的两个压缩包。
param(
    [string]$ReleaseZip,
    [string]$NsisZip,
    [string]$OutputDirectory = (Join-Path $PSScriptRoot '../../dist')
)

$ErrorActionPreference = 'Stop'
$name = 'Sidexis-0.1.0-windows-amd64'
$work = [IO.Directory]::CreateTempSubdirectory('sidexis-setup-').FullName

function Assert-FileHash([string]$Path, [string]$Expected) {
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Expected) {
        throw "SHA256 不匹配，已停止构建。$Path"
    }
}

try {
    if (!$ReleaseZip) {
        $ReleaseZip = Join-Path $work "$name.zip"
        Invoke-WebRequest "https://github.com/ZhaoJun233/Sidexis/releases/download/v0.1.0/$name.zip" -OutFile $ReleaseZip
    }
    Assert-FileHash $ReleaseZip '97eb49bc171102cbf986c5f95b6a8d253690c0cf6c252e4a293e8ce46eeee15b'
    [IO.Compression.ZipFile]::ExtractToDirectory((Resolve-Path -LiteralPath $ReleaseZip).Path, $work)
    $payload = Join-Path $work 'sidexis.exe'
    Assert-FileHash $payload 'aca2bf29413e088f275f4ca21049c977feedf5db6879b4071ec66f17877ef468'
    Assert-FileHash "$PSScriptRoot/icon.ico" '045e41c429c657dd0f916d1c7604c15e4738fe1ceb788bf25a54516a0f25efd6'

    # SHA256 取自 SourceForge 上 NSIS 项目的 3.13 文件列表。
    if (!$NsisZip) {
        $NsisZip = Join-Path $work 'nsis-3.13.zip'
        Invoke-WebRequest 'https://downloads.sourceforge.net/project/nsis/NSIS%203/3.13/nsis-3.13.zip' -UserAgent 'Wget/1.21.4' -OutFile $NsisZip
    }
    Assert-FileHash $NsisZip 'ba63dffc4410ee89193e1cb5a41989991bd77c61068da17e3156d136b7b0b3d8'
    [IO.Compression.ZipFile]::ExtractToDirectory((Resolve-Path -LiteralPath $NsisZip).Path, $work)
    $out = (New-Item -ItemType Directory -Path $OutputDirectory -Force).FullName
    $setup = Join-Path $out "$name-Setup.exe"
    & "$work/nsis-3.13/makensis.exe" /NOCONFIG /INPUTCHARSET UTF8 /WX /V3 "/DPAYLOAD=$payload" "/DOUTPUT=$setup" "$PSScriptRoot/setup.nsi"
    if ($LASTEXITCODE) { throw "NSIS 构建失败，退出码 $LASTEXITCODE" }
    $hash = (Get-FileHash -LiteralPath $setup).Hash.ToLowerInvariant()
    "$hash  $name-Setup.exe" | Set-Content -LiteralPath "$setup.sha256" -Encoding ascii
    Get-Item -LiteralPath $setup, "$setup.sha256"
} finally {
    if ([IO.Path]::GetDirectoryName($work) -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        [IO.Path]::GetFileName($work).StartsWith('sidexis-setup-')) {
        Remove-Item -LiteralPath $work -Recurse -Force
    }
}
