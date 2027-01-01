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

    $version = (Get-Content -Raw wails.json | ConvertFrom-Json).info.productVersion
    if ($version -isnot [string] -or $version -cnotmatch '\A(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}\z' -or
        ($version.Split('.') | Where-Object { [double]$_ -gt 65535 })) {
        throw '产品版本必须是适用于 Windows PE 的 major.minor.patch'
    }
    if ((Get-Content -Raw frontend/package.json | ConvertFrom-Json).version -cne $version) {
        throw 'frontend/package.json 与 wails.json 版本不一致'
    }
    $subscription = 'github.com/ZhaoJun233/sidexis/internal/ingestion/subscription'
    $ldflags = "-X main.appVersion=$version -X $subscription.clientVersion=$version"
    $buildArgs = @('build', '-platform', 'windows/amd64', '-trimpath', '-webview2', 'error')
    if ($SkipFrontend) {
        $buildArgs += '-s'
    }

    $trimmed = if ($DisableKiloOAuth) { '' } else { $KiloClientID.Trim() }
    if ($trimmed -ne '') {
        $uri = $null
        if ($trimmed -match '[\s"'']' -or -not [Uri]::TryCreate($trimmed, [UriKind]::Absolute, [ref]$uri) -or
            $uri.Scheme -ne 'https' -or
            [string]::IsNullOrEmpty($uri.Host) -or
            -not [string]::IsNullOrEmpty($uri.UserInfo) -or
            -not [string]::IsNullOrEmpty($uri.Query) -or
            -not [string]::IsNullOrEmpty($uri.Fragment) -or
            $uri.AbsolutePath -eq '/' -or
            $uri.Host -in @('localhost', '127.0.0.1', '::1')) {
            throw "KiloClientID 必须是公网可访问且不含凭据/查询参数的 HTTPS 静态文档 URL: $trimmed"
        }
        $ldflags += " -X $subscription.kiloClientID=$trimmed"
        Write-Host "已启用构建期 Kilo OAuth 客户端元数据注入: $trimmed"
    } else {
        Write-Host '未指定 KiloClientID，使用默认关闭配置构建（Kilo 登录入口保持关闭）。'
    }

    $buildArgs += @('-ldflags', $ldflags)
    & wails @buildArgs
    if ($LASTEXITCODE) { throw "Wails 构建失败: $LASTEXITCODE" }

    $exe = Join-Path $repoRoot 'build/bin/sidexis.exe'
    $info = go version -m $exe
    if (-not ($info -match 'CGO_ENABLED=0') -or -not ($info -match 'GOARCH=amd64')) {
        throw '生产程序构建参数不符（预期 CGO_ENABLED=0 且 GOARCH=amd64）'
    }
    Write-Host "构建完成: $exe"
} finally {
    $env:CGO_ENABLED = '0'
    Pop-Location
}
