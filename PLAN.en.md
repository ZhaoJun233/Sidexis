# Sidexis development and verification checklist

[简体中文](PLAN.md) · English

[First build](README.en.md#build-from-source) · [Architecture and data sources](DESIGN.en.md)

## Prerequisites

Open PowerShell 7 at the repository root on Windows 11. Follow the README to install Go, Wails CLI, Node.js and pnpm. Check runtime dependencies such as WebView2 with `wails doctor`. The race detector also requires a C compiler compatible with your Go toolchain. Keep `CGO_ENABLED=0` for regular builds.

## Automated checks

Generate the frontend assets first in a fresh checkout. Every command should exit successfully. If dependency installation fails, check the tool versions and lockfile before updating any dependencies.

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true # PowerShell 7.4+
Push-Location frontend
try {
  pnpm install --frozen-lockfile
  pnpm exec tsc --noEmit
  pnpm test --run
  pnpm build
} finally {
  Pop-Location
}
```

Back at the repository root, check the backend. The `-count=1` flag tells `go test` to bypass cached test results.

```powershell
$env:CGO_ENABLED = '0'
go vet ./...
go test -count=1 ./...
try {
  $env:CGO_ENABLED = '1'
  go test -race -count=1 ./...
} finally {
  $env:CGO_ENABLED = '0'
}
./build/windows/build-app.ps1 -SkipFrontend -DisableKiloOAuth
./build/windows/build-app.ps1 -SkipFrontend
```

If Go finds no files to embed in `frontend/dist`, check that `pnpm build` generated `frontend/dist/index.html`. See [package.json](frontend/package.json) for frontend scripts and [wails.json](wails.json) for the install, build and development server commands Wails uses.

## Windows desktop acceptance tests

Use a test account with no real logs, running instances or external quota rules. `--mock` uses a separate single-instance identifier and skips protocol registration. You still need to isolate the configuration, home directory and agent log directories. Normal startup registers the protocol for the current user. An existing instance in the same mode may receive arguments from a second launch.

```powershell
.\build\bin\sidexis.exe --mock
```

1. Look for the sidebar and tray icon. Watch the simulated session's context usage change at least twice.
2. Drag the main window by the handle and by an empty area. Press `Alt+Shift+S` to collapse it. Drag the pill and check that it stays collapsed when released. Click to expand, switch to the wide view, quit and restart. Check the relative position and screen boundaries. Selecting a docking edge again should restore edge docking.
3. Switch sessions and check logs, subtasks and the wide view. Test privacy mode with synthetic paths. Keep real logs out of screenshots and test fixtures.
4. Trigger a session alert. Check the Win32 notification's theme and background, click it to verify navigation and test Do Not Disturb. Confirm that no PowerShell child process starts during notification delivery.
5. Close the window and restore it from the tray. Quit from the tray and confirm that the window disappears and the process exits.

6. Import two simulated accounts from the same provider separately. Switch with the arrows and choose a pool from the grouped list. Check the remaining percentage, reset time and separate balances and budgets. Verify that the slim bar shows context usage and that the pill switches from remaining quota to context usage when the pool expires.

7. Remove real sources and disable outbound access before recording. Verify simulated usage does not count toward real budgets. Check independent value, freshness and attempt states, reset countdown and passed-reset hint, dimmed history cleared on restart, polling off after upgrade, preserved custom intervals and independent local budget resets. Guided refresh waits for Start and requires confirmation per stale manual pool.
8. Check [metrics](DESIGN.en.md) for seven deterministic error groups, the latest 500 requests and local calendar days, terminal denominator, rounded-down mean, nearest-rank P95 and partial costs. Compare filtered and full-range offline JSON/CSV summaries. No loopback `/metrics` service. Privacy mode must disable summary export, raw log copying and legacy CSV detail export. Numbers still reveal activity; earlier exports and clipboard history cannot be recalled.
9. Use 10,000 fixed synthetic samples. Record compute, cache-hit and cold-scan times, peak memory and executable sizes with features on and off under identical build settings. Document the environment and samples.

## Review before making and committing changes

| Area | Checks |
| --- | --- |
| New data sources | Connect discovery, live parsing and historical queries in the [registry](internal/ingestion/registry/registry.go). Use synthetic data to cover long lines, partial lines, truncation, rotation and unknown events. |
| Sessions and UI | Keep the Hub as the sole writer. Compare the [Go snapshot](internal/domain/state.go) with the [frontend types](frontend/src/types/sidexis.ts). Test selection, hiding, restoring and switching privacy mode. |
| Settings and quotas | Test fallback for damaged settings and protection of credentials. Verify that privacy placeholders cannot overwrite original values. Use mock services. |
| Windows integration | Verify hotkeys, tray exit, navigation from notifications and cleanup of file watchers. |

Review candidate files with `git status --short`, `git diff --cached --stat` and `git diff --cached --check`. Inspect each change, author details and the history to be pushed. Exclude personal paths, credentials, real logs, configuration backups and internal notes. Keep the icons and manifests required for builds. Leave generated bindings, compiled frontend assets, executables and distribution packages out of version control.

## Release the Windows x64 portable ZIP and installer

[Windows CI](.github/workflows/windows.yml) runs the automated checks on pushes to `main` and on pull requests. It checks both Kilo builds, versions, the portable package and installer payload. The workflow has read-only access to repository contents and does not create releases.

1. Check the versions in `wails.json` and `frontend/package.json`. Review remote tags and releases. Verify that the target commit on `main` passed CI.
2. Build from a fresh checkout of that commit. Check `git rev-parse HEAD` and `git status --short` before and after the build. Verify the architecture and `CGO_ENABLED=0` with `go version -m`. Check signing status and look for local paths. Include only `sidexis.exe` in the ZIP.
3. Use `info.productVersion` in `wails.json` as the source. For both builds redirect `--version` stdout, check exit code 0, `Sidexis 0.2.0`, no window or tray and matching PE versions. Verify Kilo metadata only in the enabled build. Launch without arguments in isolation and verify window and tray exit.
4. Generate trusted `SHA256SUMS.txt` from this build: one SHA256, two spaces and the exact filename per line, once each for `Sidexis-0.2.0-windows-amd64.zip` and `sidexis.exe`. With PowerShell 7.4+ and 7-Zip run `./build/windows/build-setup.ps1 -ReleaseZip ./dist/Sidexis-0.2.0-windows-amd64.zip -Sha256Sums ./dist/SHA256SUMS.txt`. Use `-NsisZip` for a cached NSIS 3.13 ZIP or `-SevenZip` for a specific `7z.exe`. The script verifies both hashes, the icon and NSIS, then extracts and compares the Setup payload.
5. In an offline sandbox test alternate drives, Chinese characters and spaces, all three options initially off and independent changes. Verify Setup blocks 0.1.0 → 0.2.0 overwrites, then uninstall first, retaining settings, and install the new version. Test same-version repair and rejection of replaced or busy files, folder changes and downgrades. Inject failures during repair and compare both old files, registry values and shortcuts. Match the installed executable hash to the ZIP copy. Uninstall must remove owned shortcuts, startup and protocol entries but preserve settings and unrelated files.
6. Verify that the tag points to the commit that passed CI. Publish the ZIP, `SHA256SUMS.txt`, Setup and its `.sha256` file with [bilingual release notes](docs/releases/v0.2.0.en.md). Download all four via `gh release download` and the public links. Check names, sizes, hashes and checksum contents.
