#requires -Version 7.0
<#
.SYNOPSIS
    构建 Windows x64 生产程序，默认通过构建期 ldflags 注入个人自托管的 Kilo Code OAuth 静态客户端元数据 URL。
.DESCRIPTION
    默认注入 https://zhaojun233.github.io/Sidexis/kilo-oauth-client.json。
    可通过 -KiloClientID 覆盖为其他个人 HTTPS 静态元数据 URL，或使用 -DisableKiloOAuth / -KiloClientID '' 关闭 Kilo Code 登录入口。
#>
param(
    [string]$KiloClientID = 'https://zhaojun233.github.io/Sidexis/kilo-oauth-client.json',
    [switch]$DisableKiloOAuth,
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

    $trimmed = if ($DisableKiloOAuth) { '' } else { $KiloClientID.Trim() }
    if ($trimmed -ne '') {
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
        Write-Host '未指定 KiloClientID，使用默认关闭配置构建（Kilo 登录入口保持关闭）。'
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
