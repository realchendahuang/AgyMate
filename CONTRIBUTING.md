# Contributing to AgyMate

Thank you for your interest in contributing to AgyMate!

## Prerequisites

- **Go** (version matching [`go.mod`](go.mod)) — the core CLI/Hub (`cmd/agymate`) builds with **no CGO or Xcode Command Line Tools required** (`CGO_ENABLED=0` across all platforms).
- **macOS Xcode Command Line Tools / Swift** (optional) — only required for building the optional macOS desktop companion (`cmd/agymate-desktop`, Wails v3 with `CGO_ENABLED=1`) or compiling `internal/dock/ax_helper.swift` (Apple Silicon macOS 15+).
- **Node.js** (optional, for `make js-check` syntax validation).
- **Bun** (only needed if modifying `mcpapp-ui/src/*` or `frontend/tokens.css` to rebuild `internal/mcpapp/dist/app.html`).

## Repository Layout

```text
cmd/
  agymate/           CLI entrypoint, setup/uninstall/config/doctor/colab/perks/dock commands
  agymate-desktop/   Optional macOS desktop companion entrypoint (Wails v3, darwin + CGO)
embeds.go            Embeds antigravity-plugin/ & magpie-plugin/ into the binary
frontend/            Embedded Web dashboard (vanilla HTML/CSS/JS, Tone UI tokens & fonts)
internal/
  cdp/               DevToolsActivePort discovery, Shadow-DOM window HUD & built-in Chinese UI engine
  colab/             Multi-account Google Colab PKCE OAuth2, CCU collector & model workbench
  config/            Config, atomic persistence, 14-day quota state
  dock/              Pure Go Gemini.app Task mode background subagent engine & ax_helper.swift
  doctor/            Cross-platform health checks & Sidecar proxy
  gui/               macOS desktop companion window, tray & assets (Wails v3)
  hooks/             Non-destructive hooks.json merge & live session tracker
  hub/               Loopback HTTP API, SSE broadcaster & polling orchestrator
  instances/         Multi-instance discovery & isolated profile lifecycle
  mcpapp/            Stdio MCP server & embedded MCP App HTML (SEP-1865)
  notify/            Telegram Bot & universal Webhook notification dispatchers
  perks/             Google AI Ultra perks vault, GCP budget guard & API key verifier
  rpc/               Local Antigravity Connect-RPC client
  service/           macOS LaunchAgent & Linux systemd --user service manager
  setup/             Self-contained setup & clean uninstall engine
  telemetry/         Read-only SQLite protobuf parser, FTS5 search & pricing overrides
  version/           Single-source build version & VCS metadata
scripts/             Prebuilt checksum-verified installer (get.sh) & source installer (install.sh)
antigravity-plugin/  Antigravity native plugin manifest, SKILL & MCP config
magpie-plugin/       Optional Magpie sidebar page plugin
mcpapp-ui/           MCP App frontend source (bundled into internal/mcpapp/dist/app.html)
```

## Local Development Workflow

```bash
# Run vet, race-detector tests, JS syntax check, and manifest version check
make verify

# Check Go formatting (enforced in CI)
gofmt -l cmd internal

# Verify Pure Go cross-compilation across macOS, Linux, and Windows
make cross-check

# Rebuild MCP App UI (only when editing mcpapp-ui/src/*)
make build-mcp-app

# Build local binary without touching system services
make build
./bin/agymate serve

# Preview setup actions safely
./bin/agymate setup --dry-run
```

## Pull Request Guidelines

1. Keep changes focused and well-tested (add unit tests for new behavior or bug fixes).
2. Preserve strict safety invariants:
   - Never relax loopback/Host/Origin/`X-AgyMate-Token` checks.
   - Never open Antigravity SQLite databases in write mode.
   - Never mutate official `main` / `ide` client lifecycles.
   - Keep `CGO_ENABLED=0` compilation green across macOS, Linux, and Windows.
3. Run `gofmt -l cmd internal`, `make verify && make cross-check` before opening a PR.
