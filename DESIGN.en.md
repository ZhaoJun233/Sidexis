# Sidexis architecture and data handling

[简体中文](DESIGN.md) · English

[Usage and builds](README.en.md) · [Development and verification](PLAN.en.md)

## Data sources

The [registry](internal/ingestion/registry/registry.go) defines candidate directories, live adapters and historical query handlers for each tool. When adding a source manually, select the configuration root. For example, if Codex CLI uses `%USERPROFILE%\.codex`, select `.codex`. The adapter locates `sessions` inside it.

| Source | Directories and support |
| --- | --- |
| Claude Code | Enabled by default at `%USERPROFILE%\.claude`. Reads sessions under `projects`. Discovery also checks `CLAUDE_CONFIG_DIR`. |
| Codex CLI | Checks `CODEX_HOME` and `%USERPROFILE%\.codex`. Reads `sessions`. |
| Pi Coding Agent, GitHub Copilot CLI, Gemini CLI, Qwen Code | The [shared adapter](internal/ingestion/transcript/adapter.go) reads matching local records. |
| Cursor, Antigravity, OpenCode, Cline, Roo Code, Kilo Code | Supports specific file layouts. Sessions may be unavailable if records exist only in a database or in the cloud. |
| Qoder, Orca | Discovery only. Live and historical parsing are unavailable. |

[Local discovery](internal/discovery/scanner.go) checks the actual log paths and detects multiple entries pointing to the same log directory. Import new sources in Settings. Pausing or removing a source stops its watcher and leaves the files intact. The fields each tool records determine which usage and subtask details Sidexis can show.

## From logs to the interface

1. The [application](app.go) reads the configuration and creates adapters for enabled sources. `--mock` adds a simulated replay. Real adapters keep running as configured.
2. The [file watcher](internal/ingestion/watcher.go) tracks log changes. The [incremental reader](internal/ingestion/tailer.go) reads JSONL by newline and buffers incomplete lines. Adapters convert tool-specific records to [SessionEvent](internal/domain/events.go) values.
3. The [Hub](internal/hub/hub.go) uses one goroutine to maintain session state. Events, session switches, configuration changes and snapshot requests arrive over channels. The frontend calls `GetSnapshot` and [subscribes to `sidexis:state`](frontend/src/hooks/useSidexisState.ts) for updates.
4. The [Windows tray and hotkey](internal/win32/tray_hotkey_windows.go) share a hidden message window. After closing the main window, use the tray or hotkey to restore it. Quitting from the tray shuts down the application, cancels background tasks and releases resources.

## Window and pill placement

[Dragging](frontend/src/hooks/useWindowDrag.ts) starts after the pointer moves four pixels. Wails handles main window dragging outside interactive controls, text selection areas and scrollbars. [Win32](internal/win32/monitor_windows.go) moves the pill. Sidexis suppresses the click at the end of a drag. A separate click expands the pill.

On release, the [application](app.go) saves the center of the monitor's work area and the relative horizontal and vertical position within the window's travel range in `placement`. The sidebar, wide view and pill share this position. When changing views or restarting, Sidexis recalculates the window bounds using the work area and DPI and keeps the window on screen. Setting the docking edge or vertical offset clears `placement` and restores edge docking.

## Metrics

- **Context usage.** The percentage compares current context tokens with the model's context window. The default warning and critical thresholds are 65% and 80%. If the [model table](internal/domain/models.go) has no match and no other window information is available, Sidexis uses 200,000 tokens. You can adjust windows and prices in Settings.
- **Request details.** The [query service](internal/query/service.go) reads the current session from memory. Today begins at local midnight. The last seven days include today and the previous six calendar days. Cross-session queries scan logs from enabled sources. Results are cached for 30 seconds by default. You can refresh them manually.
- **Costs and quotas.** Cost estimates depend on logged usage, pricing rules and exchange rates. Missing prices prevent reliable estimates. The [quota manager](internal/quota/manager.go) supports local budgets, New API, OpenRouter and custom GET requests. External rules start empty. Once configured, they poll every 300 seconds by default.

## Storage, notifications and privacy

Each tool maintains its own logs. Sidexis has no separate session database. The [configuration module](internal/config/config.go) saves preferences and rules to `%APPDATA%\Sidexis\config.json` by writing a temporary file and renaming it atomically. If the configuration is damaged, Sidexis tries to keep a backup and falls back to defaults. Backups can contain sensitive data.

Quota rules can reference credentials through environment variables or store them encrypted with Windows DPAPI. This protection does not cover ordinary fields such as endpoints, paths and session aliases. Requests carrying credentials to non-loopback addresses require HTTPS. Check service ownership and credential permissions before enabling external queries. Use dedicated read-only credentials for that service. Keep official account keys out of these rules. Checks for environment variable names and common key prefixes cannot detect every custom key.

## Subscriptions and quota pools

[Quota selection](frontend/src/utils/quota.ts) groups pools by local account ID. Switching accounts selects a pool with a measurable percentage first, then a valid pool with only a remaining amount. You can pick a specific pool from the group. The selection affects only the display and is shared by the sidebar, wide view and pill. Third-party balances and local budgets appear separately in the expanded list.

The [quota card](frontend/src/components/QuotaStrip.tsx) highlights the percentage remaining (remaining amount divided by the limit). The [slim context bar](frontend/src/components/ContextMeter.tsx) shows the percentage used by the current session. The [pill](frontend/src/components/CollapsedPill.tsx) prioritizes remaining subscription quota, including 0%. Without a valid percentage it shows context usage, or 暂无 if there is no session either.

Add subscriptions one at a time at the top of Settings. All listed subscription platforms support manual entry or JSON import. The backend exposes sign-in buttons according to the build. A refresh updates only the selected account. Collect fresh data after a restart.

The configuration stores the platform, alias, a random local ID and a salted SHA-256 hash for matching sign-in records. Keep the hash private. Plans and quotas stay in memory. Privacy mode hides aliases, plans, models and pool names, blocks imports and cancels pending sign-ins. Removing a record clears it locally and leaves the provider's authorization in place. Avoid personal information in aliases.

The review below covers publicly documented interfaces that third-party apps can use to verify subscriptions with isolated authorization. An unconfirmed interface may still exist. Signing in alone establishes neither a paid plan nor a remaining quota.

| Platform | Data access and limits |
| --- | --- |
| Google Antigravity | The [terms](https://antigravity.google/terms/) restrict direct use of official credentials. [agy usage --json](https://antigravity.google/docs/cli/commands/usage/) shows quotas for an existing sign-in. Independent sign-in and account linking remain unconfirmed. |
| OpenAI / Codex | Supports sign-in import. [App Server](https://developers.openai.com/codex/app-server/) supplies the ChatGPT account, plan, quota pools, windows and available credits. |
| Claude | The [official terms](https://code.claude.com/docs/en/legal-and-compliance) restrict third parties from offering Claude.ai sign-in. Use the [status line](https://code.claude.com/docs/en/statusline) for manual entry. |
| Gemini CLI | [CLI authentication](https://geminicli.com/docs/en/get-started/authentication/) differs from [Google identity sign-in](https://developers.google.com/identity/openid-connect/openid-connect). The latter requires a dedicated client. Access to CLI plans and quotas remains unconfirmed. |
| GitHub Copilot | The [device flow](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps) requires a dedicated OAuth app. [Seat management](https://docs.github.com/en/rest/copilot/copilot-user-management) requires organization permissions. No personal remaining-quota endpoint was confirmed. |
| Cursor | The [Analytics API](https://cursor.com/docs/account/teams/analytics-api) uses an enterprise admin key. |
| Kimi | [kimi login](https://moonshotai.github.io/kimi-cli/en/reference/kimi-command.html) configures the local CLI. An independent account and quota API remains unconfirmed. |
| Qwen | [Qwen OAuth](https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/) supports interactive CLI use. A read-only plan API for third parties remains unconfirmed. |
| Windsurf | The [enterprise API](https://docs.windsurf.com/windsurf/accounts/api-reference/api-introduction.md) requires a service key. |
| Z.ai | [Coding Plan](https://docs.z.ai/devpack/quick-start.md) uses a dedicated key. Browser authorization remains unconfirmed. |
| MiniMax | [M Plan](https://platform.minimax.io/docs/api-reference/api-overview) uses a dedicated API key. |
| Kilo Code | [OAuth 2.1](https://kilo.ai/docs/gateway/oauth) provides account, organization and credit data. Plan details are unavailable. The implementation is disabled by default pending project-hosted HTTPS client metadata. |
| OpenCode | [Console](https://opencode.ai/docs/zen/) offers tool sign-in and API keys. Third-party read-only access to account balances remains unconfirmed. |
| Other | Providers and authorization protocols vary. |
| New API, OpenRouter, custom GET | Separate rules for third-party balances. The New API template assumes 500,000 units per US dollar. Configure other rates manually. New OpenRouter rules use the [official key endpoint](https://openrouter.ai/docs/api/reference/limits). Request metrics and budgets remain independent. |

Codex runs a fresh account service over standard input and output in a separate temporary directory with an environment variable allowlist and [ephemeral storage](https://developers.openai.com/codex/config-reference/). It does not connect to existing agents or read existing credentials. The version checked was 0.177.3.

After `initialize` and `initialized`, Sidexis calls `account/login/start`, opens the official URL in the default browser and matches the login ID in `account/login/completed`. Cancellation uses `account/login/cancel`. Account matching uses the email address and workspace name from `account/read` without saving the original strings. An email address is required. Renaming a workspace may create a new record. Workspaces with the same email and name are indistinguishable. `account/rateLimits/read` prefers multiple pools and falls back to a single pool. Each window shows 100% minus the used percentage. This figure does not establish permission to send requests. Missing values appear as unknown. The service exits when the input pipe closes.

Kilo requires the project to host client metadata at its own HTTPS URL. Set `client_id` to the document URL and `client_name` to `Sidexis`. Set `redirect_uris` to contain only `http://127.0.0.1:48737/kilo/callback`, `grant_types` to contain only `authorization_code` and `response_types` to contain only `code`. Set `token_endpoint_auth_method` to `none`. At build time, pass the document URL through the Go linker option `-X github.com/ZhaoJun233/sidexis/internal/ingestion/subscription.kiloClientID=YOUR_DOCUMENT_URL`.

Sidexis requests only `kilo-gateway:profile.read`, uses PKCE S256 and a random state, verifies the issuer and sends the token only to the official profile endpoint. It identifies records by account and organization IDs. It requests no inference permissions and does not persist tokens. Callbacks stop after cancellation or a five-minute timeout.

Implementation references include CodexBar's [CLI RPC](https://github.com/steipete/CodexBar/blob/main/docs/codex.md) and [Antigravity restrictions](https://github.com/steipete/CodexBar/blob/main/docs/antigravity.md). [CC Switch](https://github.com/farion1231/cc-switch/blob/main/docs/guides/codex-official-auth-preservation-guide-zh.md) manages local sign-in caches and routing. Sidexis leaves those settings alone. Subscription displays and alerts do not use session logs. When external rules change, the Hub discards late results from the previous configuration.

Each UTF-8 JSON file holds one account, up to 64 KiB and 64 pools. The example below uses fictional data. Replace the timestamps with actual values. Use RFC 3339 with a time zone for `observedAt` and the optional `resetAt`. The local display policy expires values 15 minutes after collection or at reset, whichever comes first. Use `null` for an unknown balance and `0` for an exhausted pool. Supported `unit` values are `percent`, `requests`, `tokens`, `credits` and `usd`. For non-percentage units, you can include a total `limit`. A pool with multiple models is automatically marked as shared.

```json
{
  "provider": "Antigravity",
  "account": "Work",
  "observedAt": "2026-12-11T09:00:00+08:00",
  "pools": [
    {"pool":"Gemini group", "models":["Flash", "Pro"], "shared":true, "unit":"percent", "remaining":72, "resetAt":"2026-12-11T12:00:00+08:00"},
    {"pool":"Other window", "unit":"requests", "remaining":null}
  ]
}
```

## Notifications and protocol

The [notifier](internal/notify/notifier.go) checks Do Not Disturb, applies privacy settings to the title and body and XML-escapes the content and session link. The [Win32 notification window](internal/win32/notice_windows.go) parses and draws the notification on the tray message thread. It follows the theme and background without starting PowerShell. Clicking the body selects the session by ID. If delivery fails, Sidexis tries a tray balloon. Normal startup registers `sidexis://session/<id>` for the current user. `--mock` skips registration.

[Privacy mode](internal/domain/redact.go) masks recognizable paths and keys while leaving original logs intact. Session names and free text can still contain sensitive information. Before sharing your screen, enable redaction (隐私脱敏) and Do Not Disturb (勿扰静音). Check log summaries and notification previews first.

## Installation and removal

The [Setup wizard](build/windows/setup.nsi) installs the executable from the portable ZIP in a folder the current user chooses. Desktop and Start menu shortcuts and launch at sign-in are off by default on first install. Setup reads the current user's installation record and checks file ownership before updating the executable. Uninstall before changing folders. Uninstalling preserves settings and session logs.
