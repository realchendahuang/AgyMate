<p align="left">
  <img src="frontend/logo.svg" width="56" height="56" alt="AgyMate Logo" />
</p>

# AgyMate

**Local cockpit & flight recorder for Antigravity — real-time quota monitor, context forensics, per-project read-only SQLite billing, Markdown/handoff exporter, shareable usage recap cards, isolated multi-profile manager, and native MCP App.**

English | [简体中文](README_ZH.md)

> **Community Disclaimer:** AgyMate is an independent, unofficial open-source companion tool. It reads local Antigravity SQLite databases in strictly read-only mode (`mode=ro&_pragma=query_only(1)`) and talks only to local loopback interfaces (`127.0.0.1`). It does not modify official client binaries, never proxies/intercepts accounts, and collects zero remote telemetry.

---

## Highlights

- **Zero-Friction Single-Account First Run (Plus Optional Multi-Profile Isolation)** — Works out of the box for single-account Antigravity users with locale-aware defaults, clean EN/ZH switching, and URL `#hash` deep-linking (`#overview`, `#telemetry`, `#sessions`, `#dock`, `#colab`, `#perks`, `#doctor`, `#storage`, `#settings`). Power users can also provision, heal, launch, stop, and delete isolated sandboxes (`agymate profile ...`) while official `main` and `ide` slots stay strictly read-only.
- **Context Forensics & Real-Time `/compact` Advisor** — Inspects per-turn context growth directly from local SQLite WAL files to flag **Context Spikes**, **Prompt-Cache Busts** (`model_switch`, `idle_ttl`, `compaction`, `prefix_change`), **estimated cache-miss waste**, and **top context-heavy tools**, with live `/compact` guidance inside both the Web Console and floating Window HUD.
- **Per-Project SQLite Billing, Subagent Rollup & Subscription ROI** — Aggregates equivalent API cost (USD / CNY), prompt-cache savings, and Pro (`$20`) / Ultra (`$200`) ROI by **Project Workspace** (automatically rolling up child subagent calls into the parent workspace), model, and account across `today`, `yesterday`, `last_5h`, `last_7d`, `this_month`, and `all`. Supports custom model rates via `~/.config/agymate/pricing.json`.
- **Dual-Engine Export, Session Handoff & Shareable Usage Recap Cards** —
  - Export any local session (including pruned sessions restored read-only from FTS) as clean **Digest** or **Full** Markdown (`agymate export` or Web UI), or copy a structured **Handoff Prompt** (`--mode handoff`) to resume work cleanly in a new chat or alternate account without session amnesia;
  - Generate local **Claude-editorial SVG / PNG Usage Recap Cards** (Warm Light & App Dark) right from the Billing tab;
  - Explicit **privacy redaction toggle** (`--redact` / checkbox) lets you choose whether to mask home paths, emails, API keys/tokens, and project names.
- **Real-Time Quota, Runway Alerts & Refill Recovery Notifications** — Polls local Language Server Connect-RPC daemons for 5-hour / weekly quota buckets, hourly burn-rate runway, and live context-window breakdowns. Merges only the `"agymate"` key into `~/.gemini/config/hooks.json` and dispatches completion, error, approval-wait, **low-quota**, and **quota-refill recovery** alerts via **Telegram** and/or **Webhooks** (Slack, Discord, Feishu/Lark, DingTalk, WeCom, Bark, or HMAC-signed JSON).
- **Multi-Surface Native Experience**
  - **Antigravity Native Plugin & MCP App (v2.34+)** — Sidebar (`Plugins > AgyMate`), auxiliary pane (`+ > AgyMate`), and inline conversation cards (`agymate_hub`), with graceful text fallback in CLI/IDE.
  - **Standalone Web Dashboard** — `http://127.0.0.1:3778` (no browser-shell wrapper needed), featuring Tone UI surfaces and `⌘K` Quick Find.
  - **macOS Desktop Companion (`AgyMate.app`)** — Optional native Wails v3 macOS app (`cmd/agymate-desktop`, built via `make build-app` / `make install-app` or downloaded from GitHub Releases) with Dock icon, SSE-backed menu bar system tray showing tightest quota + exhaustion ETA or today's cost (`desktop.menuBarMode`), per-account click-to-focus/launch rows, 1-click Handoff copy & Doctor Fix, and a 4-tab quick status panel.
  - **Floating Window HUD** — Draggable Shadow-DOM status capsule showing live quota, context ring, and spend inside Antigravity windows. Launch official Antigravity `2.33+` with `agymate launch` (or `agymate launch --install-app`) without modifying the app bundle.
  - **Multi-Account Google Colab Cloud Compute & Model Workbench (`agymate colab`)** — Built-in PKCE OAuth2 CCU pool tracking plus full [colab-playground](https://github.com/scarletkc/colab-playground) (MIT) workflow: GPU selection with A100 80GB VRAM lottery, VM-side self-unassigning watchdog, `proxy_guard`-protected `127.0.0.1` SSH port forwarding, one-click Hugging Face GGUF deployment as a local OpenAI-compatible API, and headless Notebook jobs.
  - **Google AI Ultra Full-Suite Perks Vault & GCP Anti-Overcharge Workbench (`agymate perks`)** — Combined ROI ledger across all 7 independent non-competing pools, monthly GCP/Gemini API credit claim guide, read-only `gcloud` billing & 95% budget guard audit, secure `0600` local `GEMINI_API_KEY` verification & tool export snippets, and local third-party coding agent pilot scanner.
  - **Native Pure Go Gemini.app Background Subagent Dock (`agymate dock`)** — Zero-Python macOS Accessibility runner (Apple Silicon macOS 15+) wrapping `/Applications/Gemini.app` Task mode with reusable slot pooling, two-level fair locking, auto-resume, quality gates, and a built-in stdio MCP server (`agymate dock mcp`).

---

## Platform Support

| Platform | Hub / CLI / Billing / MCP App | Background Service | Multi-Profile | Status |
| :--- | :---: | :---: | :---: | :--- |
| **macOS** (`arm64` / `amd64`) | Yes (Core/Hub pure Go; Dock helper needs Xcode CLT + Accessibility) | LaunchAgent (`io.agymate.hub`) | Yes (`~/Applications` launcher) | **Tier 1** |
| **Linux** (`amd64` / `arm64`) | Yes | `systemd --user` (`agymate.service`) | Yes | **Tier 1** |
| **Windows** (`amd64` / `arm64`) | Yes (Pure Go; plugin `run-mcp.sh` requires Git Bash or WSL) | Manual (`agymate serve`) | Experimental | **Beta** |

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
agymate uninstall            # Remove service/hooks/sidecar/plugins plus /Applications/AgyMate.app, launchers & logs (keeps config)
agymate uninstall --keep-app # Same, but keep the desktop app and launchers
agymate uninstall --purge    # Also remove ~/.config/agymate and ~/.local/share/agymate
```

> **macOS desktop downloads**: Releases include both `AgyMate_<ver>_darwin_arm64.zip` and `AgyMate_<ver>_darwin_amd64.zip`. Maintainers can enable Developer ID signing and notarization with the `MACOS_CERTIFICATE_P12`, `MACOS_CERTIFICATE_PASSWORD`, `MACOS_SIGN_IDENTITY`, `APPLE_ID`, `APPLE_TEAM_ID` and `APPLE_APP_PASSWORD` repository secrets. Without them the app is ad-hoc signed: if macOS reports an unidentified developer, right-click the app → Open, or run `xattr -dr com.apple.quarantine /Applications/AgyMate.app`. CLI installs are unaffected.

> **First native Dock run on macOS**: `agymate dock` compiles the embedded Swift Accessibility helper with `swiftc` on first use. Install Xcode Command Line Tools (`xcode-select --install`) and grant Accessibility permission to your terminal/host app and `gemini-ax-helper` under System Settings → Privacy & Security → Accessibility.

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
agymate setup [--dry-run | --minimal | --no-hooks | --no-sidecar | --no-plugin | --with-magpie]
agymate uninstall [--dry-run | --purge | --keep-app]
agymate update-agy [--apply]                          # Diagnose/apply official Antigravity updates
agymate fleet [status|guardian|gc|nightshift]          # Native Dock ops control plane
agymate config path | show [--unmasked] | set <key> <val> | reset --yes
agymate service status | install | restart | uninstall
agymate serve [--addr 127.0.0.1:3778]

# Status, quota, handoff, billing, search & export
agymate open [overview|telemetry|sessions|dock|colab|perks|doctor|storage|settings] [--web]
agymate status [--watch] [--interval 5s] [--json]
agymate quota [--best] [--pool auto|gemini|claude] [--json]
agymate handoff [--pool auto|gemini|claude] [--copy] [--focus | --launch] [--no-redact] [--json]
agymate tokens --preset last_7d [--mode std|promo|nc_std|nc_promo] [--source all|antigravity|gemini-cli] [--instance main] [--workspace <path> | --cwd] [--by-workspace] [--csv | --json]
agymate search "<keyword>" [--workspace <path> | --cwd] [--limit 25]
agymate export [cascade-id|latest] [--mode digest|full|handoff] [--redact] [--copy] [--out recap.md]

# Multi-profile isolation (main and ide are strictly read-only)
agymate profile list
agymate profile create <name> [--desc "Work"] [--links full|minimal|none] [--inherit host] [--no-mcp] [--launch]
agymate profile launch|stop|delete <name>
agymate profile heal [name|--all] [--sync-env] [--upgrade-links] [--policy full|minimal|none]
agymate profile sync [name...] [--restart]        # Converge profiles after a client update (purge stale caches / graceful restart)
agymate profile bind <path> <instance> | unbind <path> | bindings [--json]

# Google Colab compute pool
agymate colab [--json]
agymate colab login [--hint user@gmail.com]
agymate colab remove <email>
agymate colab nuke [--account <email>]
agymate colab check                                     # Verify google-colab-cli (>=0.8.1) & SSH ed25519 key
agymate colab up --gpu A100 --min-vram 60 --max-hours 4 # Provision GPU with VRAM lottery & VM watchdog
agymate colab deploy --repo unsloth/Qwen3-30B-A3B-GGUF --gpu L4  # Deploy GGUF as local 127.0.0.1 OpenAI API
agymate colab deployments | extend <session> | forward --session <name> --remote-port 8000 | stop <session>
agymate colab notebook --url https://github.com/.../demo.ipynb

agymate perks [--json]                                  # Combined ROI ledger across all 7 independent pools
agymate perks probe                                     # Audit gcloud billing/budgets, API key & pilot CLIs
agymate perks claim [--tier ultra_20x|ultra_5x|pro]     # Record monthly GCP/API credit claim
agymate perks verify-key --key <KEY> --save             # Save GEMINI_API_KEY (0600) & verify live models
agymate perks budget-guard [--apply]                    # Generate or create 95% anti-overcharge budget alert

# Native Pure Go Gemini.app background subagent dock (zero Python, Apple Silicon macOS 15+)
agymate dock check | status [--all] [--json] | pool-status
agymate dock prepare-pool --dir <parent-dir> [--count 2]
agymate dock run --dir <project-dir> --brief <brief.md> [--timeout 15] [--quality-gate]
agymate dock followup --conv-id <conv_id> --dir <project-dir> --text "Add unit tests"
agymate dock stop --conv-id <conv_id> | resume | print-mcp-config
agymate dock steer --conv-id <conv_id> --dir <project-dir> --text "Switch focus to tests"
agymate dock conv-health --conv-id <conv_id> [--json]
agymate dock rename-conv --conv-id <conv_id> --title "<title>"
agymate dock mcp                                      # Zero-dependency Pure Go stdio MCP server
agymate dock batch --spec tasks.json [--watch]        # Native concurrent batch (Hub-owned)
agymate dock watch --batch <batch-id> [--json]        # Wait for a batch or task set
agymate dock cancel --task <task-id> | --batch <id>   # Cancel a native task/batch
agymate dock status --fleet [--json]                  # Merged native + legacy GeminiDock view
agymate dock migrate-legacy [--dry-run]               # Import /tmp GeminiDock state into persistent native state
agymate dock install-shim [--dry-run]                 # Route geminidock/grun/gswarm entirely to native AgyMate
agymate dock chat --prompt "..." [--dir] [--out]      # Lightweight chat, reads assistant reply
agymate dock media --kind image|video|music --prompt "..." --out-dir <dir>
agymate dock research --topic "..." --out-dir <dir> [--watch]
agymate dock gc [--max-age-hours 72] [--keep 50] [--dry-run]
agymate dock guardian status|approve-all|loop|install|mode|policy
agymate dock list tools|models|notebooks|gems|library|scheduled
agymate swarm init|validate|run|status|board|merge|resume|clean
agymate nightshift recipes|run|schedule|history

# Health audit, cache & floating window HUD
agymate launch [workspace] [--ide] [--no-cdp] [--restart] [--install-app]   # Launch official Antigravity with floating HUD
agymate doctor [--fix] [--json] [--redact]
agymate cache scan | clean [--keep 20]
```

---

## Security & Privacy

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability reporting instructions. In short:

- **100% Local Loopback**: Strictly enforces loopback remote IPs, `Host` allowlist, `Origin` filtering, and per-installation `X-AgyMate-Token` (`0600`) on all mutating HTTP routes.
- **Strictly Read-Only Telemetry**: Antigravity SQLite databases are opened with `mode=ro&_pragma=query_only(1)`, and Gemini CLI session JSON logs (`~/.gemini/tmp/`) are scanned read-only.
- **ToS-Safe Boundaries**: AgyMate provides compliant read-only monitoring, isolated `--user-data-dir` sandboxes, and `quota --best` recommendations only — it never builds OAuth reverse-proxy gateways, pools subscription tokens, spoofs device fingerprints, or sends synthetic wake-up crons.
- **No Keychain Secret Extraction**: macOS health checks inspect Keychain metadata only and never pass `-w`.
- **Safe Bug Reports**: Run `agymate doctor --redact --json` (including `agent_config` validation for MCP/Hooks/Skills/Rules) to strip home paths and email prefixes before sharing diagnostics.

---

## Development

```bash
make verify       # go vet ./..., go test -race ./..., JS syntax check, and version-check
make cross-check  # Verify Pure Go (CGO_ENABLED=0) builds across darwin/linux/windows
make build        # Build ./bin/agymate
make build-app    # Build macOS desktop companion ./bin/AgyMate.app (darwin + CGO)
make install-app  # Build & install CLI + /Applications/AgyMate.app and restart Hub
```

Contributions are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE) — see [NOTICE](NOTICE) for third-party attributions.
