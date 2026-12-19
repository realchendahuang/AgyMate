BINARY     := agymate
VERSION    ?= 0.7.2
GIT_COMMIT := $(shell git describe --tags --always --dirty 2>/dev/null || git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w -X github.com/realchendahuang/AgyMate/internal/version.Version=$(VERSION) -X github.com/realchendahuang/AgyMate/internal/version.Commit=$(GIT_COMMIT) -X github.com/realchendahuang/AgyMate/internal/version.BuildTime=$(BUILD_TIME)
JS_FILES   := frontend/i18n.js frontend/app.js internal/cdp/hud.js internal/cdp/zh_inject.js magpie-plugin/page/boot.js magpie-plugin/index.mjs mcpapp-ui/src/main.js mcpapp-ui/build.mjs
BUILD_ENV  := CGO_ENABLED=0

.PHONY: all build build-desktop build-app install-app build-mcp-app ensure-mcp-app cross-check run serve test test-race vet fmt tidy js-check check verify install install-dev clean

all: build

build-mcp-app:
	@if command -v bun >/dev/null 2>&1; then \
		cd mcpapp-ui && ([ -d node_modules ] || bun install) && bun run build; \
	elif [ -f internal/mcpapp/dist/app.html ]; then \
		echo "bun not found, using prebuilt internal/mcpapp/dist/app.html"; \
	else \
		echo "error: bun not found and internal/mcpapp/dist/app.html missing" >&2; exit 1; \
	fi

ensure-mcp-app:
	@if [ ! -f internal/mcpapp/dist/app.html ]; then \
		$(MAKE) build-mcp-app; \
	fi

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
	@codesign --force --deep --sign - bin/AgyMate.app >/dev/null 2>&1 || true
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
		cp bin/$(BINARY) "$$TMP_CLI" && \
		chmod 755 "$$TMP_CLI" && \
		(codesign --force --sign - "$$TMP_CLI" >/dev/null 2>&1 || true) && \
		mv -f "$$TMP_CLI" "$$HOME/.local/bin/$(BINARY)"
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
	@rm -rf /Applications/AgyMate.app
	@cp -R bin/AgyMate.app /Applications/AgyMate.app
	@xattr -cr /Applications/AgyMate.app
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

fmt:
	gofmt -w .

tidy:
	go mod tidy

verify: vet test-race js-check

check: verify build

install:
	VERSION="$(VERSION)" ./scripts/install.sh

install-dev:
	VERSION="$(VERSION)" MAGPIE_PLUGIN_DEV=1 ./scripts/install.sh

clean:
	rm -rf bin dist
