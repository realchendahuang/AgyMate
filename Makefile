BINARY       := agymate
DESKTOP_BIN  := agymate-desktop
VERSION      ?= $(shell sed -n 's/^version = "\([^"]*\)"/\1/p' Cargo.toml | head -n 1)
GIT_COMMIT   := $(shell git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME   := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
CARGO_ENV    := AGYMATE_GIT_COMMIT=$(GIT_COMMIT) AGYMATE_BUILD_TIME=$(BUILD_TIME)

.PHONY: all build build-desktop build-app package-macos package-web nsh-check test clippy fmt version-check check install install-app run serve clean

all: build

build:
	@mkdir -p bin
	$(CARGO_ENV) cargo build --release -p agymate-cli
	@cp target/release/$(BINARY) bin/$(BINARY)

build-desktop:
	@mkdir -p bin
	$(CARGO_ENV) cargo build --release -p agymate-app
	@cp target/release/$(DESKTOP_BIN) bin/$(DESKTOP_BIN)

build-app:
	@if [ "$$(uname -s)" != "Darwin" ]; then \
		echo "error: build-app requires macOS (Darwin)" >&2; exit 1; \
	fi
	@mkdir -p bin
	nsh package --target macos --sign -
	@rm -rf bin/AgyMate.app
	@ditto .nsh/out/AgyMate.app bin/AgyMate.app
	@echo "Built bin/AgyMate.app via nsh package (Rust + NSH $(VERSION))"

package-macos:
	nsh package --target macos

package-web:
	nsh package --target web

nsh-check:
	nsh check

test:
	cargo test --workspace

clippy:
	cargo clippy --workspace --all-targets -- -D warnings

fmt:
	cargo fmt --all

version-check:
	@CARGO_V="$(VERSION)"; \
	NSH_V="$$(sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' nsh.json | head -n 1)"; \
	PLUG_V="$$(sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' antigravity-plugin/plugin.json | head -n 1)"; \
	if [ "$$CARGO_V" != "$$NSH_V" ] || [ "$$CARGO_V" != "$$PLUG_V" ]; then \
		echo "version mismatch: Cargo.toml=$$CARGO_V nsh.json=$$NSH_V plugin.json=$$PLUG_V" >&2; exit 1; \
	fi; \
	echo "version-check OK: $$CARGO_V"

check: clippy test version-check build build-desktop

install: build
	@mkdir -p "$$HOME/.local/bin"
	@cp bin/$(BINARY) "$$HOME/.local/bin/$(BINARY)"
	@chmod 755 "$$HOME/.local/bin/$(BINARY)"
	@if [ "$$(uname -s)" = "Darwin" ]; then \
		codesign --force --identifier io.agymate.cli --sign - "$$HOME/.local/bin/$(BINARY)" >/dev/null 2>&1 || true; \
	fi
	@echo "Installed $$HOME/.local/bin/$(BINARY) ($(VERSION))"

install-app: install build-app
	@TMP_APP="/Applications/.AgyMate.app.new.$$$$"; \
		OLD_APP="/Applications/.AgyMate.app.old.$$$$"; \
		rm -rf "$$TMP_APP" "$$OLD_APP" && \
		ditto bin/AgyMate.app "$$TMP_APP" && \
		xattr -cr "$$TMP_APP" && \
		(if [ -d /Applications/AgyMate.app ]; then mv /Applications/AgyMate.app "$$OLD_APP"; fi) && \
		(mv "$$TMP_APP" /Applications/AgyMate.app || (if [ -d "$$OLD_APP" ]; then mv "$$OLD_APP" /Applications/AgyMate.app; fi; exit 1)) && \
		rm -rf "$$OLD_APP"
	@echo "Installed /Applications/AgyMate.app ($(VERSION))"

run:
	cargo run -p agymate-app

serve:
	cargo run -p agymate-cli -- serve

clean:
	rm -rf bin .nsh/out
	cargo clean
