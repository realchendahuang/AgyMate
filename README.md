# AgyMate

**Local cockpit & flight recorder for Antigravity — real-time quota monitor, context forensics, per-project read-only SQLite billing, Markdown/handoff exporter, shareable usage recap cards, isolated multi-profile manager, and native MCP App.**

English | [简体中文](README_ZH.md)

> **Community Disclaimer:** AgyMate is an independent, unofficial open-source companion tool. It reads local Antigravity SQLite databases in strictly read-only mode (`mode=ro&query_only=1`) and talks only to local loopback interfaces (`127.0.0.1`). It does not modify official client binaries, never proxies/intercepts accounts, and collects zero remote telemetry.

---

## Highlights

- **Zero-Friction Single-Account First Run (Plus Optional Multi-Profile Isolation)** — Works out of the box for single-account Antigravity users with locale-aware defaults, clean EN/ZH switching, and URL `#hash` deep-linking (`#overview`, `#telemetry`, `#sessions`, `#doctor`, `#storage`, `#settings`). Power users can also provision, heal, launch, stop, and delete isolated sandboxes (`agymate profile ...`) while official `main` and `ide` slots stay strictly read-only.
- **Context Forensics & Real-Time `/compact` Advisor** — Inspects per-turn context growth directly from local SQLite WAL files to flag **Context Spikes**, **Prompt-Cache Busts** (`model_switch`, `idle_ttl`, `compaction`, `prefix_change`), **estimated cache-miss waste**, and **top context-heavy tools**, with live `/compact` guidance inside both the Web Console and floating Window HUD.
- **Per-Project SQLite Billing, Subagent Rollup & Subscription ROI** — Aggregates equivalent API cost (USD / CNY), prompt-cache savings, and Pro (`$20`) / Ultra (`$200`) ROI by **Project Workspace** (automatically rolling up child subagent calls into the parent workspace), model, and account across `today`, `yesterday`, `last_5h`, `last_7d`, `this_month`, and `all`. Supports custom model rates via `~/.config/agymate/pricing.json`.
- **Dual-Engine Export, Session Handoff & Shareable Usage Recap Cards** —
  - Export any local session (including pruned sessions restored read-only from FTS) as clean **Digest** or **Full** Markdown (`agymate export` or Web UI), or copy a structured **Handoff Prompt** (`--mode handoff`) to resume work cleanly in a new chat or alternate account without session amnesia;
  - Generate local **Claude-editorial SVG / PNG Usage Recap Cards** (Warm Light & App Dark) right from the Billing tab;
  - Explicit **privacy redaction toggle** (`--redact` / checkbox) lets you choose whether to mask home paths, emails, API keys/tokens, and project names.
- **Real-Time Quota, Runway Alerts & Refill Recovery Notifications** — Polls local Language Server Connect-RPC daemons for 5-hour / weekly quota buckets, hourly burn-rate runway, and live context-window breakdowns. Merges only the `"agymate"` key into `~/.gemini/config/hooks.json` and dispatches completion, error, approval-wait, **low-quota**, and **quota-refill recovery** alerts via **Telegram** and/or **Webhooks** (Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or HMAC-signed JSON).
- **Multi-Surface Native Experience**
  - **Antigravity Native Plugin & MCP App (v2.34+)** — Sidebar (`Plugins > AgyMate`), auxiliary pane (`+ > AgyMate`), and inline conversation cards (`agymate_hub`), with graceful text fallback in CLI/IDE.
  - **Standalone Web Dashboard** — `http://127.0.0.1:3778` (no Electron/WebView wrapper), featuring Warm Parchment / App Dark design and `⌘K` Quick Find.
  - **Floating Window HUD & Optional Chinese UI Localization** — Draggable Shadow-DOM status capsule plus a built-in Antigravity 2.x Chinese localization engine (auto-enabled on first run under Chinese system locales; toggle anytime via `agymate zh on|off`). Launch official Antigravity `2.33+` with `agymate launch` (or `agymate launch --install-app`) without modifying the app bundle.
  - **Optional Multi-Account Google Colab Compute Pool** — Built-in PKCE OAuth2 binding (`agymate colab login`), CCU balance & hourly burn tracking, and one-click orphan VM teardown (`agymate colab nuke`).

---

## Platform Support

| Platform | Hub / CLI / Billing / MCP App | Background Service | Multi-Profile | Status |
| :--- | :---: | :---: | :---: | :--- |
| **macOS** (`arm64` / `amd64`) | Yes | LaunchAgent (`io.agymate.hub`) | Yes (`~/Applications` launcher) | **Tier 1** |
| **Linux** (`amd64` / `arm64`) | Yes | `systemd --user` (`agymate.service`) | Yes | **Tier 1** |
| **Windows** (`amd64` / `arm64`) | Yes (Pure Go) | Manual (`agymate serve`) | Experimental | **Beta** |

---

## Quick Install

AgyMate ships as a **single Pure Go (`CGO_ENABLED=0`) binary** with embedded frontend, MCP App UI, and plugin assets.

### Option 1: One-Line Installer (macOS & Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/realchendahuang/AgyMate/main/scripts/get.sh | sh
```

The script downloads the matching release archive, verifies its SHA256 checksum, installs `~/.local/bin/agymate`, and runs `agymate setup`.

### Option 2: Homebrew (macOS)

```bash
brew install realchendahuang/tap/agymate
agymate setup
```

### Option 3: Build from Source

```bash
git clone https://github.com/realchendahuang/AgyMate.git
cd AgyMate
make install
```

### Transparent Preview & Clean Uninstall

```bash
agymate setup --dry-run      # Preview every file & service path before writing anything
agymate setup --minimal      # Hub + background service only (skip Antigravity Hooks/Plugin/Sidecar)
agymate uninstall            # Cleanly remove service, AgyMate hook key, Sidecar & plugins (keeps user config)
agymate uninstall --purge    # Also remove ~/.config/agymate and ~/.local/share/agymate
```

---

## Configuration

Most users need **zero manual configuration** — `agymate setup` auto-detects Antigravity clients and starts the local Hub on `http://127.0.0.1:3778`.

### 1. Visual Settings (Web Dashboard)

Open `http://127.0.0.1:3778` (or **Plugins > AgyMate** inside Antigravity) → **Settings** to configure currency (`USD`/`CNY`), subscription baseline, warning thresholds, HUD position, Telegram Bot, Webhook (Slack/Discord/Feishu/DingTalk/WeCom/Bark), and Colab OAuth accounts.

### 2. CLI Configuration (`agymate config`)

```bash
agymate config path
agymate config show
agymate config set pricing.currency CNY
agymate config set webhook.enabled true
agymate config set webhook.url "https://hooks.slack.com/services/..."
```

### 3. Declarative Files & Environment Overrides

- **Main config (`0600`)**: `~/.config/agymate/config.json` (JSON Schema: [`config.schema.json`](config.schema.json); override via `AGYMATE_CONFIG`)
- **Custom model names & pricing (hot-reloaded)**: `~/.config/agymate/pricing.json` (override via `AGYMATE_PRICING`)
  ```json
  {
    "enums": { "1700": "New Model Pro" },
    "models": [
      { "match": "new model pro", "stdIn": 3.0, "stdCache": 0.15, "stdOut": 15.0 }
    ]
  }
  ```
- **State & credentials (`0600`)**:
  - 14-day quota snapshots: `~/.local/share/agymate/state.json` (`AGYMATE_STATE`)
  - Local CSRF/API token: `~/.config/agymate/hub.token` (`AGYMATE_HUB_TOKEN`)
  - Colab OAuth credentials: `~/.config/agymate/colab_accounts.json` (`AGYMATE_COLAB_ACCOUNTS`)
  - Optional custom Colab OAuth client: `AGYMATE_COLAB_CLIENT_ID` / `AGYMATE_COLAB_CLIENT_SECRET`

---

## CLI Cheat Sheet

```bash
# Setup, configuration & daemon
agymate setup [--dry-run | --minimal]
agymate uninstall [--dry-run | --purge]
agymate config path | show | set <key> <val> | reset --yes
agymate service status | install | restart | uninstall
agymate serve [--addr 127.0.0.1:3778]

# Status, quota, billing, search & export
agymate status [--json]
agymate quota [--json]
agymate tokens --preset last_7d [--mode std|promo|nc_std|nc_promo] [--csv | --json]
agymate search "<keyword>" [--workspace <path>] [--limit 25]
agymate export [cascade-id|latest] [--mode digest|full|handoff] [--redact] [--out recap.md]

# Multi-profile isolation (main and ide are strictly read-only)
agymate profile list
agymate profile create <name> [--desc "Work"] [--launch]
agymate profile launch|stop|heal|delete <name>

# Google Colab compute pool
agymate colab [--json]
agymate colab login [--hint user@gmail.com]
agymate colab remove <email>
agymate colab nuke [--account <email>]

# Health audit, cache, HUD & Antigravity Chinese UI localization
agymate launch [workspace] [--ide] [--install-app]   # Launch official Antigravity with HUD + Chinese UI
agymate zh on [--builtin | --script <path>] | off    # Toggle built-in Antigravity Chinese UI engine
agymate zh status | inject
agymate doctor [--fix] [--json] [--redact]
agymate cache scan | clean [--keep 20]
```

---

## Security & Privacy

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability reporting instructions. In short:

- **100% Local Loopback**: Strictly enforces loopback remote IPs, `Host` allowlist, `Origin` filtering, and per-installation `X-AgyMate-Token` (`0600`) on all mutating HTTP routes.
- **Strictly Read-Only Telemetry**: SQLite databases are opened with `mode=ro&_pragma=query_only(1)`.
- **No Keychain Secret Extraction**: macOS health checks inspect Keychain metadata only and never pass `-w`.
- **Safe Bug Reports**: Run `agymate doctor --redact --json` to strip home paths and email prefixes before sharing diagnostics.

---

## Development

```bash
make verify       # go vet ./..., go test -race ./..., and JS syntax check
make cross-check  # Verify Pure Go (CGO_ENABLED=0) builds across darwin/linux/windows
make build        # Build ./bin/agymate
```

Contributions are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) — see [NOTICE](NOTICE) for third-party attributions.
