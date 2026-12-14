#requires -Version 7.0
<#
.SYNOPSIS
    构建 Windows x64 生产程序，支持按需通过构建期 ldflags 注入个人托管的 Kilo Code OAuth 元数据 URL。
.DESCRIPTION
    默认不传 -KiloClientID 时与标准构建完全一致（Kilo 登录入口保持关闭）。
    需要启用时，请传入已部署在个人 HTTPS 站点或 GitHub Pages 上的静态客户端元数据 JSON URL。
#>
param(
    [string]$KiloClientID = '',
    [switch]$SkipFrontend
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
Push-Location $repoRoot
try {
    $env:CGO_ENABLED = '0'

    $buildArgs = @('build', '-platform', 'windows/amd64', '-trimpath', '-webview2', 'error')
    if ($SkipFrontend) {
        $buildArgs += '-s'
    }

    if ($KiloClientID.Trim() -ne '') {
        $trimmed = $KiloClientID.Trim()
        $uri = $null
        if (-not [Uri]::TryCreate($trimmed, [UriKind]::Absolute, [ref]$uri) -or
            $uri.Scheme -ne 'https' -or
            [string]::IsNullOrEmpty($uri.Host) -or
            -not [string]::IsNullOrEmpty($uri.UserInfo) -or
            -not [string]::IsNullOrEmpty($uri.Query) -or
            -not [string]::IsNullOrEmpty($uri.Fragment) -or
            $uri.AbsolutePath -eq '/' -or
            $uri.Host -in @('localhost', '127.0.0.1', '::1')) {
            throw "KiloClientID 必须是公网可访问且不含凭据/查询参数的 HTTPS 静态文档 URL: $trimmed"
        }
        $ldflags = "-X github.com/ZhaoJun233/sidexis/internal/ingestion/subscription.kiloClientID=$trimmed"
        $buildArgs += @('-ldflags', $ldflags)
        Write-Host "已启用构建期 Kilo OAuth 客户端元数据注入: $trimmed"
    } else {
        Write-Host '未指定 KiloClientID，使用默认配置构建（Kilo 登录入口保持关闭）。'
    }

    & wails @buildArgs

    $exe = Join-Path $repoRoot 'build/bin/sidexis.exe'
    $info = go version -m $exe
    if (-not ($info -match 'CGO_ENABLED=0') -or -not ($info -match 'GOARCH=amd64')) {
        throw '生产程序构建参数不符（预期 CGO_ENABLED=0 且 GOARCH=amd64）'
    }
    Write-Host "构建完成: $exe"
} finally {
    Pop-Location
}
