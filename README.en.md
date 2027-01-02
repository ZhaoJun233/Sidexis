<p align="center"><a href="README.md">简体中文</a> · English</p>

<h1 align="center"><img src="frontend/public/sidexis.png" width="32" alt=""> Sidexis</h1>

<p align="center">
  <strong>A Windows 11 sidebar for AI coding sessions</strong><br>
  Switch between subscription accounts and check remaining quota alongside your editor. Track context usage, subtasks and request times for Claude Code and Codex CLI.
</p>

<p align="center">
  <a href="docs/releases/v0.2.0.en.md"><strong>v0.2.0 changes and upgrade guide</strong></a> ·
  <a href="https://github.com/ZhaoJun233/Sidexis/releases/latest">Latest release</a>
</p>

<p align="center">
  <a href="#getting-started">Getting started</a> ·
  <a href="#subscriptions-and-quotas">Subscriptions and quotas</a> ·
  <a href="#privacy-and-costs">Privacy and costs</a> ·
  <a href="#build-from-source">Build from source</a>
</p>

<p align="center">
  <a href="docs/images/session.gif"><img src="docs/images/session.gif" width="540" alt="Inspect simulated quota pools, current-session latency and error categories, then see the pill fall back to context usage when the selected pool expires."></a><br>
  <sub>Recorded in Chinese with simulated data. Screenshots of the <a href="docs/images/sidebar.png">sidebar</a>, <a href="docs/images/accounts.png">account groups</a> and <a href="docs/images/requests.png">request details</a>.</sub>
</p>

The sidebar follows the active session by default. To keep one session in view, select it at the top and click the pin (锁定会话). Click a task under 子 Agent to see its log entries. Select 异常 to show errors.

To find today's slowest request, open the wide view (宽查询视图), select Today (今日) and sort by total duration (按总耗时) in descending order. Expand the first row to see input, output and cache usage. You can also choose the current session (当前会话) or the last seven days (近 7 天).

## Getting started

To upgrade from 0.1.0, quit from the tray, uninstall the old version in Windows Settings, then install the new version. Uninstall preserves personal settings and logs. Setup blocks cross-version overwrites.

You need Windows 11 x64 and the [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/). Choose matching files from the same [release](https://github.com/ZhaoJun233/Sidexis/releases). Windows may warn about unsigned programs. The examples below use 0.2.0.

- **Portable ZIP**. Compare both the archive and the extracted `sidexis.exe` with their entries in a trusted `SHA256SUMS.txt` before running.
- **Setup**. Compare the installer with its `.sha256` file. The wizard installs for the current user in a folder you choose. Desktop and Start menu shortcuts and launch at sign-in are unchecked on first install. Setup remembers the folder on reinstall. Uninstalling preserves your settings.

```powershell
Get-FileHash .\Sidexis-0.2.0-windows-amd64.zip -Algorithm SHA256
Get-FileHash .\sidexis.exe -Algorithm SHA256
Get-FileHash .\Sidexis-0.2.0-windows-amd64-Setup.exe -Algorithm SHA256
```

1. **Connect a tool.** Claude Code is enabled by default. For Codex CLI or another tool, open Settings and find 本机 Agent 自动发现. Click 重新扫描 to rescan, select the sources and click 导入已选 to import them.
2. **View a session.** Send a message in the connected tool. Once it writes to its local log, select the session at the top of the sidebar. When context usage reaches the critical threshold or a tool needs approval, click the session notification to return to that session.
3. **Move the window.** Drag the six-dot handle or an empty area. Press `Alt+Shift+S` to collapse the window into a pill. Drag the pill to move it or click to expand it. Sidexis remembers the relative position across views and restarts. Choosing a docking edge resets it.
4. **Quit Sidexis.** Closing the window leaves Sidexis in the system tray. Choose 退出 Sidexis from the tray menu to quit.

If the sidebar still says 等待 Agent 会话, check that the source is enabled, the directory is readable and the log has new entries. With privacy mode off, you can also add the configuration root manually. For a default Codex CLI setup, select `.codex` and leave `sessions` to the adapter. Sidexis can detect some tools without being able to read their sessions. Usage and subtask details vary by tool. See [data sources](DESIGN.en.md#data-sources).

## Subscriptions and quotas

You can view local sessions without importing a subscription. To see plans and remaining quotas, open 订阅账号 in Settings with privacy mode off.

Import and refresh each account separately, even for the same provider. Use the arrows beside 订阅额度 to switch accounts. Click the account count to see pools grouped by account and select one. The sidebar and wide view highlight its remaining percentage and reset time. Third-party balances and local budgets have their own section (独立余额与预算). Switching the displayed account leaves your CLI sign-in unchanged.

The slim bar below shows how much context the active session has used. The collapsed pill shows [remaining quota](docs/images/quota.png) first. If the selected pool disappears, choose another. Official pools use source keys and window roles, not display order. If the selected pool expires or has no usable percentage, it shows [context usage](docs/images/context.png) or 暂无 if there is no active session.

- **Sign in.** Default production builds support OpenAI / Codex and Kilo Code sign-in. For OpenAI / Codex, install the official Codex CLI and verify that you trust the `codex.exe` on your `PATH`. For Kilo Code, Sidexis uses OAuth 2.1 PKCE backed by self-hosted static client metadata on GitHub Pages (`https://zhaojun233.github.io/Sidexis/kilo-oauth-client.json`). Click 登录导入 for the provider and authorize on its official page in your browser. Sidexis assigns a random alias and shows the plan, quota windows or credits returned. Refreshing requires authorization again. Choosing the wrong account leaves the original record intact. You can cancel at any time. Sign-in times out after five minutes. Removing a local record leaves the provider's authorization in place.
- **Import manually.** For any supported subscription provider, click 导入订阅账号 to enter usage figures or load a [single-account JSON file](DESIGN.en.md#subscriptions-and-quota-pools). Give each account a distinct alias. Manual records stay separate from sign-in records. List models that draw on the same quota in one pool. The sidebar marks it as shared (共享).

Available values, freshness and the last refresh result are independent. After 15 minutes or at reset, whichever comes first, the sidebar dims the last known subscription balance. The countdown indicates when the reset time has passed, not whether quota was replenished. History stays in memory; refresh after restarting. Guided refresh lists accounts before you start authorizing them one at a time. Confirm stale manual values pool by pool.

## Requests and errors

The wide view summarizes filtered requests. The current session covers the latest 500 requests by full completion time across enabled sources sharing that session ID. You can expand each row separately even when sources have the same name. The sidebar adds costs calculated separately for each source. For cumulative token counts beyond the safe integer range, `≥` marks a lower bound (1 P = 10¹⁵). Today starts at local midnight; seven days includes today and six previous calendar days. Error rate is (failed + rate limited) / (successful + failed + rate limited), or zero without terminal requests. Unknowns are separate. Valid durations use a rounded-down mean and nearest-rank P95. With missing prices, estimates cover only the priced subset. Logs and requests are counted separately using seven deterministic categories: rate limit, timeout, network, tool failure, permission denied, context limit and other.

Metric summaries are offline JSON/CSV only, with no loopback `/metrics` service. The wide view exports the current filter; Settings exports a full-range summary. When `tokensSaturated` is true in JSON or CSV, the token total is a lower bound.

## Privacy and costs

Sidexis reads local session logs without controlling agents, modifying hooks or creating a separate session database. Hiding a session removes it from the live list and leaves the original log intact.

- **Screen sharing.** Turn on redaction (隐私脱敏) and Do Not Disturb (勿扰静音) before sharing. Privacy mode uses an allowlist and disables offline summary exports, raw log copying and legacy CSV detail exports. Numbers still reveal activity. Previously exported files and clipboard history cannot be recalled. Check screenshots and notification previews first.
- **Local settings.** `%APPDATA%\Sidexis\config.json` stores preferences, source paths, session aliases, subscription providers, account aliases, local identifiers, matching hashes and quota rules. Keep this file, backups and real logs private. Normal startup registers the `sidexis://` protocol for the current user. Launch at sign-in is off by default. Sidexis checks the Windows startup entry against this executable at launch using Windows ordinal case-insensitive comparison, not visual similarity. Settings and tray switches are read-only if the entry points elsewhere, lacks the canonical double-quoted full path with backslashes or cannot be read.
- **Costs.** Estimates use logged usage and pricing rules. A missing price may appear as `--`. Check the provider's bill for actual charges.
- **Third-party balances and local budgets.** External polling defaults to off on fresh installs and upgrades. Valid previous intervals remain as custom choices. Local budgets use logs independently and reset daily or monthly. Missing configured or previously observed directories (even after restart) and truncated or failed scans show unknown usage without clearing warnings. An unused built-in default source may be absent. Cached readings retain their original timestamps. If the tray warns that the local observation flag was not saved, restore write access and save a preference. Otherwise a missing built-in source may go undetected after restart. Private quota titles omit hidden fields. Missing prices make costs unknown or a lower bound when partially priced. Token budgets are unaffected. In privacy mode, refresh local budgets without external requests. External quota rules send GET requests to your chosen services and may include credentials. Use trusted endpoints and dedicated read-only credentials for each service. Prefer environment variables and keep keys out of URLs.
- **Config sync (standard WebDAV).** Available in Settings via standard RFC 4918 WebDAV (`PROPFIND`, `MKCOL`, `PUT`, `GET`). Syncs only whitelisted non-sensitive preferences (theme, thresholds, currency/exchange rate, custom pricing, model window overrides and credential-free quota templates). Remote endpoints require HTTPS (loopback HTTP is allowed locally) and block cross-origin redirects. Optional credentials are stored via environment variable references or Windows DPAPI encryption, never echoed to the UI or written into sync bundles. Pulling merges strictly by whitelist without overwriting local paths, API secrets, subscription summaries or session aliases. The automatic polling switch, WebDAV server address (including its port) and credentials stay on this device. The sync bundle has no separate field for a local listening port. Quota templates retain any explicit port in the target URL, including for loopback addresses. New or retargeted external rules stay paused until confirmed locally. Privacy mode hides connection details and disables all sync actions.
- **Local rules awareness (read-only).** Checks only whether common `AGENTS.md` / `CLAUDE.md` files exist in your global directory or active session workspace without reading file contents or writing to disk. Privacy mode hides filenames and keeps only match counts.

> **Use a separate Windows test account for public demos.** `./sidexis.exe --mock` adds a simulated replay while enabled real sources continue to run. Simulated usage does not count toward real budgets. Remove real sources and disable outbound access before recording.

## Build from source

Open PowerShell 7 at the repository root on Windows 11 x64. Go 1.27.5 or later is required. Within the Node.js 24 series, jsdom 31.3.0 requires at least 24.15.0. The tested toolchain uses Go 1.27.5, Wails CLI 2.17.2, Node.js 24.22.1 and pnpm 12.6.0. Make sure the directory where Go installs executables is on `PATH`.

```powershell
$env:CGO_ENABLED = '0'
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails doctor
Push-Location frontend
pnpm install --frozen-lockfile
pnpm build
Pop-Location
pwsh -NoProfile -File build/windows/build-app.ps1 -SkipFrontend
.\build\bin\sidexis.exe
```

The frontend version must match `info.productVersion` in `wails.json`. `--version` prints the version and exits. Production builds inject the repository's Kilo metadata URL by default; override it with `-KiloClientID` or disable it with `-DisableKiloOAuth`. To include the frontend build, run:

```powershell
pwsh -NoProfile -File build/windows/build-app.ps1
```

[main.go](main.go) embeds `frontend/dist`. On a fresh checkout, build the frontend before running Go checks. Run `wails dev` at the repository root for desktop development. `pnpm dev` in `frontend` starts only the frontend server.

[Architecture and metrics](DESIGN.en.md) · [Development and verification](PLAN.en.md) · [Go dependencies](go.mod) · [Frontend dependencies](frontend/package.json)
