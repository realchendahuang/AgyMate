BINARY       := agymate
VERSION      ?= $(shell sed -n 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' internal/version/version.go | head -n 1)
GIT_COMMIT   := $(shell git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME   := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS      := -s -w -X github.com/realchendahuang/AgyMate/internal/version.Version=$(VERSION) -X github.com/realchendahuang/AgyMate/internal/version.Commit=$(GIT_COMMIT) -X github.com/realchendahuang/AgyMate/internal/version.BuildTime=$(BUILD_TIME)
JS_FILES     := frontend/i18n.js frontend/app.js internal/cdp/hud.js magpie-plugin/page/boot.js magpie-plugin/index.mjs mcpapp-ui/src/main.js mcpapp-ui/build.mjs
BUILD_ENV    := CGO_ENABLED=0
MCP_APP_DIST := internal/mcpapp/dist/app.html
MCP_APP_DEPS := $(wildcard mcpapp-ui/src/*) mcpapp-ui/build.mjs mcpapp-ui/package.json frontend/tokens.css

.PHONY: all build build-desktop build-app install-app build-mcp-app ensure-mcp-app cross-check run serve test test-race vet fmt tidy js-check version-check check verify install install-dev clean

all: build

build-mcp-app:
	@if command -v bun >/dev/null 2>&1; then \
		cd mcpapp-ui && ([ -d node_modules ] || bun install) && bun run build; \
	elif [ -f $(MCP_APP_DIST) ]; then \
		echo "bun not found, using prebuilt $(MCP_APP_DIST)"; \
	else \
		echo "error: bun not found and $(MCP_APP_DIST) missing" >&2; exit 1; \
	fi

$(MCP_APP_DIST): $(MCP_APP_DEPS)
	@$(MAKE) build-mcp-app

ensure-mcp-app: $(MCP_APP_DIST)

build: ensure-mcp-app
	@mkdir -p bin
	$(BUILD_ENV) go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/agymate

build-desktop: ensure-mcp-app
	@if [ "$$(uname -s)" != "Darwin" ]; then \
		echo "error: build-desktop requires macOS (Darwin) with CGO_ENABLED=1" >&2; exit 1; \
	fi
	@mkdir -p bin
	MACOSX_DEPLOYMENT_TARGET=13.0 CGO_ENABLED=1 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY)-desktop ./cmd/agymate-desktop

build-app: build-desktop
	@rm -rf bin/AgyMate.app bin/AppIcon.iconset
	@mkdir -p bin/AgyMate.app/Contents/MacOS bin/AgyMate.app/Contents/Resources bin/AppIcon.iconset
	@cp bin/$(BINARY)-desktop bin/AgyMate.app/Contents/MacOS/AgyMate
	@if command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then \
		sips -z 16 16     internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_16x16.png      >/dev/null; \
		sips -z 32 32     internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_16x16@2x.png   >/dev/null; \
		sips -z 32 32     internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_32x32.png      >/dev/null; \
		sips -z 64 64     internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_32x32@2x.png   >/dev/null; \
		sips -z 128 128   internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_128x128.png    >/dev/null; \
		sips -z 256 256   internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_128x128@2x.png >/dev/null; \
		sips -z 256 256   internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_256x256.png    >/dev/null; \
		sips -z 512 512   internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_256x256@2x.png >/dev/null; \
		sips -z 512 512   internal/gui/icon-1024.png --out bin/AppIcon.iconset/icon_512x512.png    >/dev/null; \
		cp internal/gui/icon-1024.png bin/AppIcon.iconset/icon_512x512@2x.png; \
		iconutil -c icns bin/AppIcon.iconset -o bin/AgyMate.app/Contents/Resources/AppIcon.icns; \
		rm -rf bin/AppIcon.iconset; \
	fi
	@printf '%s\n' \
		'<?xml version="1.0" encoding="UTF-8"?>' \
		'<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
		'<plist version="1.0"><dict>' \
		'<key>CFBundleName</key><string>AgyMate</string>' \
		'<key>CFBundleDisplayName</key><string>AgyMate</string>' \
		'<key>CFBundleIdentifier</key><string>cc.agymate.desktop</string>' \
		'<key>CFBundleVersion</key><string>$(VERSION)</string>' \
		'<key>CFBundleShortVersionString</key><string>$(VERSION)</string>' \
		'<key>CFBundleExecutable</key><string>AgyMate</string>' \
		'<key>CFBundleIconFile</key><string>AppIcon</string>' \
		'<key>CFBundlePackageType</key><string>APPL</string>' \
		'<key>LSMinimumSystemVersion</key><string>13.0</string>' \
		'<key>NSHighResolutionCapable</key><true/>' \
		'<key>NSPrincipalClass</key><string>NSApplication</string>' \
		'</dict></plist>' > bin/AgyMate.app/Contents/Info.plist
	@SIGN_ID="$${AGYMATE_CODESIGN_IDENTITY:--}"; \
		if [ "$$SIGN_ID" = "-" ]; then \
			codesign --force --deep --sign - bin/AgyMate.app >/dev/null 2>&1 || echo "warn: ad-hoc codesign failed for bin/AgyMate.app" >&2; \
		else \
			codesign --force --options runtime --timestamp --sign "$$SIGN_ID" bin/AgyMate.app/Contents/MacOS/AgyMate; \
			codesign --force --options runtime --timestamp --sign "$$SIGN_ID" bin/AgyMate.app; \
			codesign --verify --deep --strict bin/AgyMate.app; \
		fi
	@echo "Built bin/AgyMate.app"

install-app: build build-app
	@pkill -x AgyMate >/dev/null 2>&1 || true
	@i=0; while pgrep -x AgyMate >/dev/null 2>&1 && [ $$i -lt 30 ]; do sleep 0.1; i=$$((i + 1)); done; \
		if pgrep -x AgyMate >/dev/null 2>&1; then \
			pkill -9 -x AgyMate >/dev/null 2>&1 || true; \
			j=0; while pgrep -x AgyMate >/dev/null 2>&1 && [ $$j -lt 10 ]; do sleep 0.1; j=$$((j + 1)); done; \
		fi
	@mkdir -p "$$HOME/.local/bin"
	@TMP_CLI="$$HOME/.local/bin/.$(BINARY).new.$$$$"; \
		SIGN_ID="$${AGYMATE_CODESIGN_IDENTITY:--}"; \
		cp bin/$(BINARY) "$$TMP_CLI" && \
		chmod 755 "$$TMP_CLI" && \
		(if [ "$$SIGN_ID" = "-" ]; then \
			codesign --force --identifier io.agymate.cli --sign - "$$TMP_CLI" >/dev/null 2>&1 || echo "warn: ad-hoc codesign failed for $$TMP_CLI" >&2; \
		else \
			codesign --force --options runtime --timestamp --identifier io.agymate.cli --sign "$$SIGN_ID" "$$TMP_CLI"; \
		fi) && \
		mv -f "$$TMP_CLI" "$$HOME/.local/bin/$(BINARY)" || (rm -f "$$TMP_CLI"; exit 1)
	@HEALTH_ADDR="$$( "$$HOME/.local/bin/$(BINARY)" config show 2>/dev/null | sed -n 's/.*"listenAddr"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 )"; \
		HEALTH_ADDR="$${HEALTH_ADDR:-127.0.0.1:3778}"; \
		SVC="gui/$$(id -u)/io.agymate.hub"; \
		launchctl kickstart -k "$$SVC" >/dev/null 2>&1 || true; \
		i=0; ready=0; \
		while [ $$i -lt 28 ]; do \
			if curl -fsS --noproxy '*' "http://$${HEALTH_ADDR}/api/health" >/dev/null 2>&1; then ready=1; break; fi; \
			if [ $$i -eq 10 ] || [ $$i -eq 22 ]; then launchctl kickstart -k "$$SVC" >/dev/null 2>&1 || true; fi; \
			sleep 0.5; i=$$((i + 1)); \
		done; \
		if [ $$ready -ne 1 ]; then echo "warn: io.agymate.hub not ready on http://$${HEALTH_ADDR} after 14s; launching AgyMate.app anyway" >&2; fi
	@"$$HOME/.local/bin/$(BINARY)" setup --bin "$$HOME/.local/bin/$(BINARY)" --no-service --no-wait >/dev/null || echo "warn: agymate setup plugin/hooks/sidecar sync failed" >&2
	@TMP_APP="/Applications/.AgyMate.app.new.$$$$"; \
		OLD_APP="/Applications/.AgyMate.app.old.$$$$"; \
		rm -rf "$$TMP_APP" "$$OLD_APP" && \
		ditto bin/AgyMate.app "$$TMP_APP" && \
		xattr -cr "$$TMP_APP" && \
		(if [ -d /Applications/AgyMate.app ]; then mv /Applications/AgyMate.app "$$OLD_APP"; fi) && \
		(mv "$$TMP_APP" /Applications/AgyMate.app || (if [ -d "$$OLD_APP" ]; then mv "$$OLD_APP" /Applications/AgyMate.app; fi; exit 1)) && \
		rm -rf "$$OLD_APP" || (rm -rf "$$TMP_APP"; exit 1)
	@touch /Applications/AgyMate.app
	@/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f /Applications/AgyMate.app >/dev/null 2>&1 || true
	@open /Applications/AgyMate.app
	@echo "Installed /Applications/AgyMate.app and restarted io.agymate.hub"

cross-check: ensure-mcp-app
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o /dev/null ./cmd/agymate
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -o /dev/null ./cmd/agymate
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o /dev/null ./cmd/agymate
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -o /dev/null ./cmd/agymate
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agymate
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go vet ./...
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...

serve: build
	./bin/$(BINARY) serve

test:
	@if [ "$$(uname -s)" = "Darwin" ]; then \
		SDK_VER="$$(xcrun --show-sdk-version 2>/dev/null || echo 13.0)"; \
		CGO_LDFLAGS="-O2 -g -mmacosx-version-min=$$SDK_VER" go test ./...; \
	else go test ./...; fi

test-race:
	@if [ "$$(uname -s)" = "Darwin" ]; then \
		SDK_VER="$$(xcrun --show-sdk-version 2>/dev/null || echo 13.0)"; \
		CGO_LDFLAGS="-O2 -g -mmacosx-version-min=$$SDK_VER" go test -race ./...; \
	else go test -race ./...; fi

vet:
	go vet ./...

js-check:
	@if command -v node >/dev/null 2>&1; then \
		for f in $(JS_FILES); do node --check "$$f"; done; \
	else \
		echo "node not found, skipping JS syntax check"; \
	fi

version-check:
	@VER="$$(sed -n 's/^[[:space:]]*Version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' internal/version/version.go | head -n 1)"; \
		if [ -z "$$VER" ]; then echo "error: failed to parse Version from internal/version/version.go" >&2; exit 1; fi; \
		fail=0; \
		check_json() { \
			file="$$1"; \
			got="$$(sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$$file" | head -n 1)"; \
			if [ "$$got" != "$$VER" ]; then echo "version mismatch: $$file has '$$got', expected '$$VER'" >&2; fail=1; fi; \
		}; \
		check_json antigravity-plugin/plugin.json; \
		check_json magpie-plugin/package.json; \
		check_json mcpapp-ui/package.json; \
		if ! grep -q '__AGYMATE_VERSION__' mcpapp-ui/src/main.js; then \
			echo "version mismatch: mcpapp-ui/src/main.js must read __AGYMATE_VERSION__" >&2; fail=1; \
		fi; \
		if [ ! -f $(MCP_APP_DIST) ] || ! grep -qF "\"$$VER\"" $(MCP_APP_DIST); then \
			echo "version mismatch: $(MCP_APP_DIST) missing or does not contain \"$$VER\"" >&2; fail=1; \
		fi; \
		if [ "$$fail" -ne 0 ]; then exit 1; fi; \
		echo "Version OK: $$VER (all manifests and MCP App dist aligned)"

fmt:
	gofmt -w .

tidy:
	go mod tidy

verify: vet test-race js-check version-check

check: verify build

install:
	VERSION="$(VERSION)" ./scripts/install.sh

install-dev:
	VERSION="$(VERSION)" MAGPIE_PLUGIN_DEV=1 ./scripts/install.sh

clean:
	rm -rf bin dist
