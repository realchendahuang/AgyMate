# Changelog

All notable changes to AgyMate are documented in this file.

## [Unreleased]

### Added
- **Cross-instance session library**: paginated `GET /api/sessions` (`offset` / `hasMore`) and token-protected `POST /api/sessions/export` that bundles selected conversations into a redacted ZIP of Markdown files. The Sessions view now supports page selection, batch Markdown/handoff export, per-row handoff copy and incremental "load more".

## [0.10.0] - 2026-12-26

### Changed
- **0.10.0 hardening & polish**:
  - `listenAddr` now rejects non-loopback bindings at startup and on config PUT.
  - `agymate uninstall` removes `/Applications/AgyMate.app`, `~/Applications` launchers and logs; `--keep-app` preserves them.
  - Hardened MCP App rendering (single-quote escaping, loopback-only hub links) and aligned `open_dashboard` tabs with the shipped UI.
  - Unified Dock naming across the Web UI, MCP tool titles and docs; refreshed README platform matrix, uninstall and first-run notes.
  - CI now verifies `mcpapp-ui` source/dist sync with Bun, cancels superseded PR runs and enforces job timeouts; release verification runs the cross-compile matrix.
  - macOS desktop releases are built for both `arm64` and `amd64`, with optional Developer ID signing and notarization when repository secrets are configured.
- **Native Dock P1 fusion — zero Python control plane**:
  - Embedded the full GeminiDock AX helper and added native `chat` / `media` / `research` / `list` / `gc` / `guardian` / `nightshift` commands.
  - Added `agymate swarm` native DAG scheduler with worktree isolation, dependency waves, state/board, squash merge and rollback.
  - Added `agymate nightshift` native recipes + LaunchAgent scheduler, and `agymate dock guardian` native approve-all/loop/install/mode/policy.
  - `geminidock` / `grun` / `gswarm` shims now route 100% to native AgyMate; Python fallback removed.
  - MCP server grew to 19 tools (chat/media/research/gc/swarm/guardian/nightshift/list).
- **Native Dock P0 fusion (GeminiDock → AgyMate)**:
  - Added native `agymate dock batch/watch/cancel/batches` backed by the in-process Go engine, exposed via Hub `/api/dock/batch*` (with `/api/geminidock/batch*` aliases) and MCP tools `batch` / `watch` / `cancel` / `batches`.
  - `GET /api/geminidock/fleet` now merges native and legacy GeminiDock tasks/batches into one read model with `source: native|legacy` markers.
  - Added `agymate dock migrate-legacy` to import GeminiDock pool/ledger/terminal history into the persistent native state directory.
  - Added `agymate dock install-shim` to route `geminidock`/`grun` to native Dock.

## [0.9.0] - 2026-12-23

### Added
- **Quota Flight-Computer & 1-Click Switch + Handoff (`agymate handoff`)**:
  - Upgraded `EstimateRunway` with adaptive recent-sprint + cycle burn estimation, exposing `minutesUntilEmpty`, `exhaustAtUnix`, `safeBurnPctPerHour`, and `paceRatio` alongside `hoursUntilEmpty`.
  - Enhanced `GET /api/quota/recommend` with burn-runway scoring and `standbyCandidates` (offline profiles whose cached reset window has rolled over to 100%, ready to launch).
  - Added `agymate handoff [--pool auto|gemini|claude] [--copy] [--focus|--launch]` to generate a redacted session handoff prompt, copy it to the clipboard, and focus/launch the healthiest account in one command.
- **Native macOS Menu Bar Superpower Upgrade (`AgyMate.app`)**:
  - Upgraded `AgyMate.app` tray menu with live per-account quota rows (click-to-focus online / click-to-launch offline), dynamic recommended-switch shortcut, 1-click **Copy Latest Handoff**, conditional **Doctor Fix** item when issues exist, and SSE-driven near-real-time tray updates via `/api/events`.
  - Persisted `desktop.menuBarMode` (`quota_eta` | `quota` | `cost` | `off`) in `config.json` with urgent minute-level ETA glance (`G5h 18% · 42m`) and today-cost display.
- **Per-Workspace Efficiency Forensics & Actionable Insights**:
  - Extended `TelemetryReport.ByWorkspace` with `cacheBusts`, `wastedUsd`, `compactedTurns`, `subagentCostUsd`, `efficiencyScore`, and joined `boundInstance`, plus deterministic `TelemetryReport.Insights` and `OverviewPayload.WorkspaceBindings`.
- **Zero-Friction Daily CLI & Native MCP App Parity**:
  - Added `agymate open [view]`, `agymate status --watch [--interval 5s]`, `agymate tokens --workspace / --cwd / --by-workspace`, `agymate search --cwd`, and `agymate export --copy`.
  - Upgraded `agymate_hub` MCP Server (`internal/mcpapp`) with `recommend_quota` and `export_session` (default `redact: true`), `source`/`workspace` filters on `get_tokens`/`search_sessions`, `profile_sync` in `app_action`, `dock`/`colab`/`perks` tabs in `open_dashboard`, and loopback `Proxy: nil` transport.
  - Added `release-macos-app` job in `.github/workflows/release.yml` to build and attach `AgyMate_<ver>_darwin_<arch>.zip` + `.sha256` to GitHub Releases.

### Changed
- **Backend Performance, Concurrency & Security Hardening**:
  - Eliminated subprocess spawning and redundant task-dir scans on `GET /api/overview` (caching `sw_vers`, `swiftc`, `GetGeminiAppPIDs`, single-pass pool summary, and short TTL Dock snapshots).
  - Eliminated 3-second full-history telemetry rescans & `WalkDir` churn in `SyncCDPOnce` (cached deduplicated Gemini CLI records, immutable `*Snapshot` memoization, zero-alloc protobuf wire scanner on cold SQLite scans).
  - Parallelized Connect-RPC sub-calls and independent `doctor.RunChecks` probes; added semantic dirty-checking to `RecordAccountSnapshot` and mtime/TTL caches to instance discovery; enforced loopback `Proxy: nil` on CDP/Colab tunnels, strict loopback/Host/Origin checks on Sidecar proxy, and dial-time SSRF guard on Webhooks.
  - Wired embedded `antigravity-plugin` FS into `doctor.FixSafe` so `agymate doctor --fix` auto-installs/updates missing plugins, synced embedded plugin/hooks/sidecar during `make install-app`, and surfaced `brokenSymlinkNames` in `doctor`.
- **True 100/100 Tone UI v1.3, Zero-Flicker Rendering & Asset Slimming**:
  - Fixed 390px/404px header collision, balanced font weights for `100/100` live Tone inspector, and resolved `TONE-MOT-010` modal Escape timing; moved Accounts above collapsed idle Colab bar, surfaced 15m burn rate & Recommended Switch pill, added keyed DOM patching on SSE ticks, bilingual `⌘K` actions + keyboard shortcuts, streaming-safe `hud.js` + shared Shadow CSS, hidden-tab pause in `zh_inject.js`, and tree-shook `magpie-plugin/page/tone.css`.

### Fixed
- Fixed 4 invalid `agymate dock` CLI examples in `antigravity-plugin/skills/agymate/SKILL.md` (guarded by `TestSkillDocCLICommandsMatchCobra`), removed dead `MenuBarSummary()` in `internal/hub/overview.go`, fixed `SummarizeLatestByCascade` sort key and workspace-filtered `ImageEvent` attribution, and fixed racy "New Profile" tray action in `AgyMate.app`.

## [0.8.0] - 2026-12-20

### Added
- **Unified Ecosystem Capabilities (Strictly ToS-Safe & Read-Only)**:
  - **Gemini CLI Read-Only Billing Aggregation**: Scans `~/.gemini/tmp/**/chats/session-*.json` strictly read-only with mtime/size caching and deduplication, merging `gemini-cli` usage into `agymate tokens --source all|antigravity|gemini-cli` and `/api/telemetry?source=...` (the dashboard source toggle stays hidden when no Gemini CLI logs exist).
  - **Workspace → Instance Bindings**: Added optional `workspaceBindings` in `config.json` with longest path-boundary prefix matching (`agymate profile bind|unbind|bindings`), allowing `agymate launch <workspace>` to route straight to the bound sandbox without touching OS Keychain secrets.
  - **Agent Config Silent-Failure Diagnostics (`agent_config`)**: New read-only `agymate doctor` check validating `mcp_config.json` / `settings.json`, `hooks.json` command executability, `skills/*/SKILL.md` frontmatter, and empty/oversized `GEMINI.md` / `AGENTS.md` without exposing secrets or file contents.
  - **macOS Menu Bar Quota Glance**: `AgyMate.app` tray displays the tightest active quota bucket (e.g. `G5h 62%`) reusing the existing refresh cycle with a toggleable menu item.
  - **Compliant Read-Only Quota Recommendation (`agymate quota --best`)**: Pure read-only recommendation (`GET /api/quota/recommend?pool=auto|gemini|claude`) selecting the healthiest non-mismatched instance with the highest remaining quota. **Explicitly excludes** OAuth reverse-proxy gateways, token pooling, device-fingerprint spoofing, and synthetic wake-up crons to stay fully compliant with Google ToS.

### Changed
- **Extreme Minimalist UI & Tone UI v1.3 Alignment (100/100)**:
  - Slimmed `frontend/tokens.css` (`243.6 KB → 89.3 KB`, **−63.4%**, synced to `magpie-plugin/page/tone.css`) and `internal/cdp/zh_inject.js` (`431.4 KB → 388.6 KB`, **−42.8 KB**).
  - Unified A-wing brand mark across Web UI, SVG/PNG recap export cards, MCP App, Magpie, and Antigravity plugin; collapsed Quick Panel (`404px`) to 4 core tabs; locked font weights to `400/500/600` (`data-tone-font="system"` on Magpie host).
  - Achieved `100/100` (`0E/0W`) across all 4 `tone.mjs verify` viewports, `verify --motion` (`errors=0`, `loaf=0`), and lossless `ZH → EN → ZH` roundtrip switching without mutating user-generated text.
- **Build, CI/Release & Packaging Hardening**:
  - Single-source `VERSION` read from `internal/version/version.go`, new `make version-check`, file-dependency rebuild rules for `internal/mcpapp/dist/app.html`, `ditto` atomic `.app` swap in `make install-app`, POSIX positional-arg safety + CRLF/`*` checksum handling + rate-limit guidance in `scripts/get.sh`, read-only `go mod tidy -diff` and OFL font licenses in `.goreleaser.yaml`, and aligned `ci.yml` / `release.yml` checks (including Darwin `SDK_VER` `CGO_LDFLAGS`).
  - Updated `NOTICE` (`github.com/wailsapp/wails/v3`, MIT), `SECURITY.md` (`gemini_api_key` and `dock` `0600` artifacts), and `CONTRIBUTING.md`.

### Fixed
- **Security, Isolation & Billing Reliability**:
  - Enforced `uuidRe` validation on `ExportConversation` to block path traversal (`400 Bad Request`).
  - Prevented cross-account quota contamination into sandbox `QuotaHistory` when `accountMismatch` is detected.
  - Switched `PUT /api/config` to nested deep merge (enabling partial updates and disabling Colab cleanly), rejected malformed JSON/enum fallbacks, and masked secret output in `agymate config set`.
  - Guarded `uninstall --purge` against deleting shared parent directories and skipped host `launchctl bootout` / `magpie plugin rm` when running with isolated `HOME` / `AGYMATE_CONFIG` / `AGYMATE_STATE`.
  - Hardened Colab `nuke` error reporting, watchdog/cost-guard failure handling, `dock` fair locking & `0700`/`0600` permissions, explicit errors on non-`-` `AGYMATE_CODESIGN_IDENTITY` signing failures (removing `--deep` for real certs), and fixed the midnight boundary bug in `internal/telemetry/store_test.go`.

## [0.7.2] - 2026-12-19

### Changed
- **Single-Source Tone CSS & MCP App Slimming**: Removed duplicate `mcpapp-ui/src/tone.css` (238 KB); `mcpapp-ui/build.mjs` now reads `frontend/tokens.css` directly with brace-aware tree-shaking and minification (CSS **226 KB → 67 KB**, `internal/mcpapp/dist/app.html` **560 KB → 404 KB**, −27.8%).
- **Colab OAuth Callback Brand Refresh**: Replaced the legacy ray SVG and warm-parchment/Newsreader styles in `writeOAuthResultHTML` with the A-wing brand mark and Tone UI Radix Sand light/dark palette.
- **Stable Wails v3 Dependency**: Pinned `github.com/wailsapp/wails/v3` from `v3.2.0-nightly.20261123` to the stable `v3.1.0` release.
- **Much Faster Isolated Tests & Cleaner Darwin Test Output**: Prevented `internal/hub` and `internal/mcpapp` tests from probing host Antigravity processes/SQLite DBs (with `-race`: `internal/hub` **96.4s → 4.0s**, `internal/mcpapp` **49.5s → 1.2s**), and passed `-mmacosx-version-min=<sdk>` via `CGO_LDFLAGS` in Darwin `make test`/`test-race` to eliminate `ld: warning` noise without altering the `13.0` app build target.

## [0.7.1] - 2026-12-19

### Fixed
- **Colab Session Extend & Browser URL Validation**: Bounded `POST /api/colab/sessions/{name}/extend` `addHours` to `(0, 24]` (rejecting `NaN`/`Inf`/oversized values that could overflow `time.Duration`), and validated `http`/`https` schemes in `openURLInBrowser`.
- **IPv6 Loopback `Host` Guard**: Updated `isAllowedHost` to accept `[::1]` and `[::1]:<port>` alongside `127.0.0.1`/`localhost`, matching `isLoopbackOrigin` (with unit tests).
- **Tighter Local File Permissions**: Changed `internal/dock` runtime task briefs, alive markers, results, lock tickets, and lock files from `0644` to `0600`.
- **Minor Reuse & Hygiene**: Reused `defaultNotifyHTTPClient` in `notify.NewClient()`, constructed `dockEngineConfigFromApp` once in `hub.NewServer()`, dynamically read `listenAddr` during `make install-app` health polling, set `MACOSX_DEPLOYMENT_TARGET=13.0` for Darwin `make test`/`test-race`, ignored local `AGENTS.md`, and ran `gofmt`.

### Changed
- **CI Checks**: Added `gofmt -l cmd internal` enforcement on `ubuntu-latest` and a `cmd/agymate-desktop` compile check on `macos-latest`.
- **Documentation**: Documented the `AgyMate.app` macOS desktop companion (`make build-app` / `make install-app`), added `agymate dock` to the English README highlights, and aligned read-only SQLite URI wording (`mode=ro&_pragma=query_only(1)`).

## [0.7.0] - 2026-12-19

### Added
- **macOS Desktop Companion App (`AgyMate.app`)**: Added Wails v3 native macOS desktop companion (`cmd/agymate-desktop`, `internal/gui`) with Regular activation policy (Dock icon, window focus/unminimise), menu bar system tray, and updated A-wing brand mark & icons across Web UI, MCP App, Magpie, and Antigravity plugin.
- **Smooth Antigravity Auto-Update Convergence**: AgyMate now records the installed bundle version and the set of running sandbox windows on every poll. When Antigravity's Squirrel updater replaces `/Applications/Antigravity.app` (which kills every isolated window sharing that bundle), the Hub detects the version bump, automatically heals every stopped sandbox in the background (purges stale Chromium/Electron caches, repairs home symlinks and shell bridges, refreshes `.gemini` shared assets, stamps the new version and re-suppresses the sandbox updater), and exposes the update in `GET /api/overview` (`appVersion`, `pendingRestart`, `versionUpdate`).
- **Post-Update Window Restore & One-Click Sync**: `POST /api/instances/resume` relaunches the windows that were running immediately before the update (with spacing), `POST /api/instances/sync` converges all profiles (`restart=true` gracefully restarts running windows), `POST /api/instances/{id}/restart` handles a single window, and `POST /api/instances/version-ack` dismisses the banner. The dashboard shows a version-update banner with **一键同步 / 同步并重启 / 恢复更新前窗口** actions, and account cards expose `待同步` / `待重启` badges.
- **`agymate profile sync [name...] [--restart]`**: CLI convergence pass with a JSON report, plus a new `客户端版本` column in `agymate profile list` and version hints in `agymate status`.
- **Doctor `profile_app_version` & `profile_dev_sync` Checks**: Flags stopped profiles whose recorded version lags the installed bundle, running windows executing the pre-update binary, and dev toolchain symlink/env drift across isolated profiles.
- **Colab Compute Workbench, Gemini.app Dock & Ultra Perks**: Added Colab workbench (`cmd/agymate/colab_cmd.go`, `internal/colab/`), Pure Go Gemini.app dock/subagent engine (`cmd/agymate/dock_cmd.go`, `internal/dock/`), and Google AI Ultra perks & GCP budget guard (`cmd/agymate/perks_cmd.go`, `internal/perks/`).
- **Sandbox Dev Toolchain Sync & Shell RC Bridge**: Overhauled dev toolchain synchronization, safe migration, host-home detection, and managed shell rc bridge to restore host `HOME` inside isolated terminals while keeping sandbox credentials isolated.

### Changed
- **Tone UI Refresh & Performance Decoupling**: Aligned Web UI (`frontend/`), MCP App (`mcpapp-ui/`), and Magpie plugin surfaces with Tone UI tokens & bundled fonts, decoupled cross-platform builds, and reduced CDP/telemetry polling overhead.

### Fixed
- **Antigravity v2.41+ Unified OAuth Token Discovery**: `ExtractAccountInfo` now prefers `jetski-standalone-oauth-token-unified` when `antigravity-unified-session` is present (and compares modification times otherwise), keeping isolated profile account detection accurate on v2.41+.
- **macOS Sandbox Keychain Prompt Suppression**: Isolated macOS Antigravity launches now pass `--use-mock-keychain` so Chromium/Electron `os_crypt` does not pop macOS keychain dialogs when `~/Library/Keychains` is intentionally omitted.
- **CDP Window Drag & Embedded Browser Filtering**: Prevented `#agymate-overlay-host` from blocking titlebar window dragging (`#1`), and filtered `ScanTargets` to the instance's own Hub HTTP/HTTPS ports (or Antigravity window titles before Hub discovery) so HUD and Chinese localization are not injected into embedded browser pages on unrelated loopback ports (`#2`).
- **Stale `run.pid` PID-Reuse False Positives**: `findProfilePID` no longer accepts a recycled PID merely because its command contains "Antigravity"; it now requires the process command line to still carry that profile's `--user-data-dir`, so a post-update main-window relaunch cannot make a dead sandbox look "running" and block its relaunch.
- **Profile Metadata Backfill**: Healing a profile without `profile.json` (or with an empty `name`/`version`) now writes complete metadata instead of repeatedly reporting a spurious version change.

## [0.6.1] - 2026-12-02

### Fixed
- **Prevent Leaked-Account Cache & HUD Poisoning**: When an isolated sandbox reports a mismatched live RPC account (`accountMismatch`), `reconcileInstanceSnapshot` now skips `RecordAccountSnapshot` entirely instead of writing the foreign account's plan and quota into the sandbox's `state.json` cache. `BuildOverview` and `buildHUDData` also strip leaked plan/quota/model/strip attribution.
- **Keep `SandboxAccount` Clean From `app_storage.json` Fallback**: `discoverProfile` now binds `SandboxAccount` strictly from the sandbox's own OAuth token file rather than falling back to `data/app_storage.json`, preventing brand-new profiles from masking an account leak.
- **Wire Live Account-Mismatch & Removed-Symlink Diagnostics in Doctor**: Activated `accountMismatches` reporting in `profile_oauth` across macOS (`doctor_darwin.go`) and Linux/Windows (`doctor_other.go`), preserved live mismatch state during `GET /api/doctor` and `POST /api/doctor/fix` (bypassing the 60s stale cache after repair), and included `symlinksRemoved` in `FixSafe` reports.
- **Eliminate 15s New-Window HUD Delay**: `SyncCDPOnce` now fast-probes `DevToolsActivePort` on disk with a 120ms loopback TCP liveness check (ignoring stale files from crashed profiles), and post-launch sync runs at 1.5s / 5s so newly opened windows receive the HUD and localization within ~2–3s.

### Added
- **Peer-Level Default-Slot Launch & One-Click "Enable HUD"**: `main` and `ide` can now be launched with `--remote-debugging-port=0` from the Web UI, MCP App, and `POST /api/instances/{id}/launch`, and gracefully restarted to enable the HUD via `RestartMainAppWithCDP` (strictly signaling the target PID with `SIGTERM` without touching other isolated windows) or `agymate launch --restart`. Destructive `/stop`, `/heal`, and `/delete` routes remain strictly protected (`403 Forbidden`) for `main` and `ide`.
- **End-to-End Isolation & HUD Warnings**: Added `账号串号` / `共享钥匙串` / `无浮窗` badges and bilingual (`zh`/`en`) tooltips across the Web Dashboard, MCP App, `agymate status`, and `agymate profile list`, alongside unified peer-level slot labels (`系统默认` / `独立空间`).

## [0.6.0] - 2026-11-29

### Fixed
- **Antigravity 2.36 Isolated-Instance Account Leak (`main` account bleeding into sandboxes)**: Antigravity 2.36 replaced the `SSH_CONNECTION`-based keychain bypass with an active `authstore.keychainAvailable` probe, so an isolated profile that symlinked the host `Library/Keychains` silently authenticated as the main account. `healHomeSymlinks` no longer creates that link and now removes it from existing sandboxes (reported via `symlinksRemoved`); verified on-device that the sandbox falls back to its own `jetski-standalone-oauth-token` once the link is gone. No tokens are deleted or rotated by the repair.
- **Silent Account Overwrite in Hub**: When a sandbox's live RPC email disagreed with its own OAuth token, the poll loop rewrote the instance (and `state.json`) to the foreign account, merging isolated profiles into the main account row. The sandbox token is now authoritative: the instance keeps its own identity, the mismatch is surfaced via `accountMismatch`, and the leaked account's plan/quota/context is never attributed to the sandbox or used for quota alerts and refill bookkeeping.
- **Keychain-Leak Diagnostics**: `agymate doctor` and `profile list` now report sandboxes that still share the host keychain (`hostKeychainLinked`), and isolated profiles expose `sandboxAccount` / `accountMismatch` in `/api/overview` instead of failing silently.

### Added
- **`agymate export` Conversation Export**: Read-only Markdown export of local sessions in `digest` / `full` / `handoff` modes, with `--redact` masking home directories, email addresses, bearer tokens, API keys, Telegram bot tokens, and PEM private keys. Also available as `GET /api/conversation/export`.
- **Workspace-Scoped Telemetry & Search**: `agymate search --workspace` and `QueryTelemetryFiltered` / `SearchConversationsFiltered` let the CLI, Web UI, and HUD scope token billing and conversation hits to a single project workspace.
- **Quota Refill Recovery Alerts**: New `telegram.notifyQuotaRefill` (default on) sends a bilingual alert when a previously low or exhausted quota pool recovers to >= 80%, deduplicated per reset window via `state.quotaRefillSent`.
- **Forensics Summary & Cache-Bust Waste**: Conversation detail now includes a forensics summary and `estimateCacheBustWasteUSD`, plus a compact context-window hint in the HUD (`buildHUDCompactHint`).

### Changed
- **Chinese Localization Auto-Detection**: `cdp.zhInject` now defaults to `false` in config/schema and is auto-enabled on first run when the system locale is Chinese (`IsChineseSystemLocale`), instead of being forced on for every user.
- **Colab CLI Path Optional**: `colab.cliPath` defaults to empty and falls back to the built-in OAuth flow, so an external orchestrator is no longer assumed to exist.
- **HUD, Dashboard & MCP App Refresh**: Updated `internal/cdp/hud.js`, the Notion-Tatami dashboard (`frontend/`), the native MCP App (`mcpapp-ui/`), and the Magpie plugin page/icon for the new export, workspace, and forensics surfaces.
- **Sidecar & Config Plumbing**: Reworked `internal/doctor/sidecar.go` registration/repair paths and extended `config.schema.json` for the new notification, Colab, and CDP defaults.

## [0.5.1] - 2026-11-24

### Added
- **Minimal Circular Quota Ring Cards**: Upgraded Web Dashboard (`frontend/`) and built-in MCP App (`mcpapp-ui/`) account cards from linear quota bars to compact SVG circular progress rings (`Gemini 5h`, `Gemini W`, `Claude W`, and live `Context`) with smart deduplicated account prefixes and compact currency formatting.
- **Per-Instance Missing-CDP Visibility**: `agymate doctor`, the Web Dashboard Doctor CDP table & overview instance tooltips, HUD sync feedback, and the MCP App Profiles tab now explicitly identify running Antigravity instances that lack an active `DevToolsActivePort` (even when other windows already have CDP) and provide exact restart instructions.
- **macOS Profile Launcher Icons**: `~/Applications/Antigravity (<profile>).app` launcher bundles now inherit the official `Antigravity.app` icon when available.

### Changed
- **CDP HUD Fast-Path Sync (~96% Less Payload)**: `internal/cdp/watcher.go` now sends a lightweight fingerprint-checked update expression (`~2KB`) on routine 3-second sync ticks instead of resending and reparsing the full `~60KB` `hud.js` script on every tick, falling back to full injection only on first attach, page reload, or script version change.
- **Reduced Overview Network & i18n Overhead**: Removed the unused `/api/quota/history` request and dead sparkline helper from `frontend/app.js` overview refreshes; deduplicated `EXACT` keys in `frontend/i18n.js` and added `data-tip-title` translation support plus complete EN patterns for circular ring tooltips.
- **CI JS Syntax Parity**: Added `frontend/i18n.js` and `internal/cdp/zh_inject.js` to `.github/workflows/ci.yml` syntax checks to match `Makefile`.

### Fixed
- **Magpie Sandboxed Iframe Blank Dashboard (`SecurityError`)**: Fixed `safeStorageGet/Set/Remove` in `frontend/app.js` evaluating bare `localStorage` before entering `try/catch`, which aborted `wireEvents()` and left the overview blank inside Magpie's `sandbox="allow-scripts"` (opaque `null` origin) iframe; added automated opaque-origin regression tests.
- **CDP `hudInstances` Teardown & Map Pruning**: Fixed `Watcher.SyncAll` not removing existing HUDs from instances excluded via `cdp.hudInstances`, and pruned closed target keys from `lastSeen`.
- **Backend Hardening**: Sanitized `preset` in `GET /api/telemetry/export.csv` `Content-Disposition`, guarded `cfg.Colab.Enabled` mutation under `cfgMu` in the Colab OAuth callback, exited SSE loops promptly on write errors, and removed a no-op post-exit goroutine in `agymate launch`.

## [0.5.0] - 2026-11-23

### Changed
- **Notion Tatami Workspace UI Redesign**: Rebuilt the Web Dashboard (`frontend/`), built-in MCP App (`mcpapp-ui/`), and Magpie boot page (`magpie-plugin/page/`) around crisp paper surfaces (`#ffffff` / `#191919`), warm-stone collapsible workspace sidebar (`#f7f6f3` / `#202020`), `1px` hairlines, 10-hue Tatami status tags, CJK + Latin typography guardrails (`tabular-nums`), and zero-bounce `75ms` / `150ms` motion.
- **Active vs. Recessed Account Hierarchy**: Online account cards sit on elevated `#ffffff` (`#262625` dark) cards with `1px` borders while offline accounts recede onto borderless `#f6f5f4` (`#222221` dark) stone surfaces; unified multi-instance footers into a single hairline disclosure row.
- **Settings Sub-Tabs & Copy Decluttering**: Split the 28-row Settings wall into 4 focused tabs (`常规与计价` / `浮窗与汉化` / `通知` / `Colab 算力`), removed 30+ redundant `?` tooltip icons, shortened verbose labels and confirmation dialogs across all views, collapsed overflow live sessions (`> 6`), tightened 26-week heatmap cell sizing, and updated the bilingual i18n dictionary.
- **Responsive & Sidecar Parity**: Narrow viewports (`<= 780px`) and `sidecar-mode` collapse cleanly into a single-row top navigation bar with zero horizontal overflow or duplicate header titles.

### Added
- **`⌘K` / `Ctrl+K` Quick Find Modal**: Keyboard-first quick jump across views, per-account billing filters, and common workspace actions with full arrow/Enter/Escape navigation.

## [0.4.0] - 2026-11-23

### Added
- **Built-in Antigravity Chinese UI Localization Engine**: Embedded the dynamic Antigravity 2.x Chinese localization engine (`internal/cdp/zh_inject.js`) directly inside the AgyMate binary (`cdp.zhInject: true` by default). Works out of the box with zero external files while preserving optional external `inject.js` override (`cdp.zhScriptPath`).
- **CDP Enhanced Launch for Antigravity 2.33+ (`agymate launch`)**: Added `agymate launch [workspace]` (`--ide`, `--no-cdp`, `--install-app`) to start official Antigravity with an ephemeral localhost CDP port (`--remote-debugging-port=0`) — restoring both the top-right floating HUD and dynamic Chinese UI localization without modifying `/Applications/Antigravity.app` or touching code signatures.
- **macOS Quick Launcher App (`Antigravity (AgyMate).app`)**: `agymate launch --install-app` generates `~/Applications/Antigravity (AgyMate).app` (with official icon) for one-click Spotlight/Dock launching.
- **`agymate zh on | off`**: Toggle Antigravity client Chinese localization from CLI (with `--builtin` and `--script <path>` flags) and immediately sync running CDP targets via local Hub; enhanced `agymate zh status` with engine source metadata.

### Changed
- **Automatic CDP Port for Isolated Profiles**: `agymate profile launch` automatically appends `--remote-debugging-port=0` whenever `cdp.enabled && (cdp.windowHud || cdp.zhInject)` is enabled so multi-account sandboxes always get the floating HUD and Chinese localization on Antigravity 2.33+.
- **Updated Dashboard Settings & Doctor Checks**: Clarified localization controls in Web Settings (with full Chinese/English i18n) and updated `agymate doctor` to recognize the built-in localization engine and surface `agymate launch` guidance when Antigravity 2.33+ runs without CDP.

## [0.3.0] - 2026-11-22

### Added
- **Self-contained `agymate setup` & `agymate uninstall`**: Embedded `antigravity-plugin/` and `magpie-plugin/` into the Go binary; supports `--dry-run`, `--minimal`, granular component flags, non-destructive hook removal, and `--purge`.
- **`agymate config` subcommands**: `path`, `show [--unmasked]`, `set <key> <value>`, and `reset --yes`.
- **Universal Webhook Notifications**: Auto-detects Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or generic JSON with optional HMAC-SHA256 signing (`X-AgyMate-Signature`), configurable from both CLI and Web Settings.
- **Hot-reloaded Custom Model Pricing (`~/.config/agymate/pricing.json`)**: Override or add model enum names and per-1M token rates without recompiling.
- **Redacted Diagnostics (`agymate doctor --redact`)**: Strips home directories and email prefixes for safe sharing in bug reports.
- **Custom Colab OAuth Client Override**: Supports `AGYMATE_COLAB_CLIENT_ID` and `AGYMATE_COLAB_CLIENT_SECRET`.
- **Open-Source Release Automation**: Added `.goreleaser.yaml`, GitHub Actions CI/Release workflows, `scripts/get.sh` checksum-verified installer, `config.schema.json`, bilingual READMEs, `SECURITY.md`, `CONTRIBUTING.md`, and `NOTICE`.

### Changed
- **100% Pure Go (`CGO_ENABLED=0`)**: Replaced deprecated CoreServices CGO calls in `internal/doctor/doctor_darwin.go` with native macOS `plutil` + AppKit `NSWorkspace` JXA, enabling zero-CGO cross-compilation across macOS, Linux, and Windows.
- **Cross-Platform Process Discovery**: Replaced Unix-only `ps -axo` with POSIX `ps -eo` on Unix and PowerShell `Win32_Process` JSON enumeration on Windows.
- **Portable Binary Resolution**: `install-hooks`, Sidecar registration, and `run-mcp.sh` now resolve the active executable / `PATH` / Homebrew paths cleanly instead of assuming `~/.local/bin/agymate`.
- **Simplified `scripts/install.sh`**: Now compiles the Pure Go binary and delegates all setup steps to `agymate setup`.

### Fixed
- Fixed `.gitignore` accidentally ignoring `internal/mcpapp/dist/app.html` (`dist/` → `/dist/`), preventing broken clean builds without Bun.
- Fixed lock race and unmasked credential echo in `PUT /api/config` (`handlePutConfig`).
- Removed leftover scratch file and desktop wrapper references.

## [0.2.0] - 2026-11-18

### Added
- Antigravity v2.34+ native plugin & MCP App (`agymate_hub`) with sidebar, auxiliary pane, and inline card support.
- Multi-account Google Colab PKCE OAuth2 compute pool monitoring and VM teardown (`agymate colab`).
- Per-account aggregation with offline quota snapshots and 14-day compacted quota trends.
- Cross-platform background service management (`launchd` / `systemd --user`) and `X-AgyMate-Token` CSRF protection.
- Magpie page plugin with offline health preflight and theme variable syncing.

## [0.1.0] - 2026-11-14

### Added
- Initial release with local Hub, CLI, read-only SQLite token telemetry, CDP window HUD, isolated multi-profile management, lifecycle Hooks, and Telegram notifications.
