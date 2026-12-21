# The recipes (clean's rm -rf too) name paths relative to the working
# folder, so they run only in reroute's own, known by its go.mod: run from
# another one (make -f path/to/Makefile) they would act there. make -C
# works. go.mod is read relative to the working folder, so a path with
# spaces (or a symlinked Makefile) changes nothing.
ifneq ($(shell sed -n 's/^module //p' go.mod 2>/dev/null),github.com/remocode/reroute)
  $(error run make in reroute's folder (make -C path/to/reroute), not in $(CURDIR))
endif

# A tag may hold $, ( or `, which the shell lines below would run: the
# version keeps only what a version is spelled with.
VERSION ?= $(or $(shell node build/release.mjs version 2>/dev/null),dev)
# Validate in make before a version reaches any shell recipe.
VERSION_CHARS = 0 1 2 3 4 5 6 7 8 9 A B C D E F G H I J K L M N O P Q R S T U V W X Y Z a b c d e f g h i j k l m n o p q r s t u v w x y z . _ + -
stripVersion = $(if $(2),$(call stripVersion,$(subst $(firstword $(2)),,$(1)),$(wordlist 2,100,$(2))),$(1))
ifneq ($(call stripVersion,$(VERSION),$(VERSION_CHARS)),)
  $(error invalid VERSION)
endif
ifeq ($(VERSION),)
  $(error VERSION must not be empty)
endif
BUILD_REVISION = $(shell git rev-parse HEAD)
BUILD_STATE = $(if $(shell git status --porcelain),dirty,clean)
LDFLAGS  = -s -w -X main.version=$(VERSION) -buildid=reroute-$(VERSION)-$(BUILD_REVISION)-$(BUILD_STATE)
TAGS     = production

# The desktop GUI links the platform webview through cgo on macOS and Linux, so it is built natively.
# macOS 12 is the oldest Go (1.25 and later) runs on; Info.plist says so too.
ifeq ($(shell uname -s),Darwin)
  export CGO_CFLAGS  = -mmacosx-version-min=12.0
  export CGO_LDFLAGS = -mmacosx-version-min=12.0
endif
# On Linux, GTK 3 and WebKitGTK 4.1: older distributions have them, where
# Wails' default GTK 4 and WebKitGTK 6 would leave them out.
ifeq ($(shell uname -s),Linux)
  TAGS += gtk3
endif

.PHONY: build install test test-ui app icons release release-windows release-linux release-macos check-release-version release-checksums release-verify release-test clean dev dev-once

build:
	go build -tags "$(TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o reroute .

install:
	go install -tags "$(TAGS)" -trimpath -ldflags="$(LDFLAGS)" .

test:
	go vet -tags "$(TAGS)" ./... && go test -tags "$(TAGS)" ./...

# The browser regressions under internal/gui/tests: the real pages in
# Playwright's Chromium and WebKit; see internal/gui/tests/README.md.
UI_TESTS = $(wildcard internal/gui/tests/*.test.cjs)
# Files are independent and run in parallel; 1 diagnoses a flaky one.
UI_TEST_CONCURRENCY ?= 2

test-ui:
	@test -n "$(UI_TESTS)" || { echo "no GUI tests found under internal/gui/tests" >&2; exit 1; }
	node --test --test-concurrency=$(UI_TEST_CONCURRENCY) $(UI_TESTS)

# macOS bundle: menu bar app with no Dock icon (LSUIElement).
app: build
	@mkdir -p reRoute.app/Contents/MacOS reRoute.app/Contents/Resources
	@cp reroute reRoute.app/Contents/MacOS/reroute
	@cp build/darwin/reroute.icns reRoute.app/Contents/Resources/reroute.icns
	@sed 's/@VERSION@/$(or $(WINVER),0.0.0)/' build/darwin/Info.plist > reRoute.app/Contents/Info.plist
	@cp build/darwin/Assets.car reRoute.app/Contents/Resources/Assets.car
	@echo "  reRoute.app"

icons:
	@python3 build/icon/sync-logo.py
	@go run build/icon/gen.go tray internal/gui/tray.png
	@cp internal/gui/tray.png internal/gui/reroute-tray.png
	@go run build/icon/gen.go tray-flap internal/gui/trayflap
	@go run build/icon/gen.go app 64 internal/gui/icon.png
	@cp internal/gui/icon.png internal/gui/assets/icons/reroute.png
	@for s in 16 32 48 64 128 256; do \
		go run build/icon/gen.go app $$s build/windows/reroute-$$s.png; cp build/windows/reroute-$$s.png build/windows/icon-$$s.png; \
	done
	@go run build/icon/gen.go app 1024 internal/gui/icon-1024.png
	@cp internal/gui/icon-1024.png internal/gui/reroute-icon.png
	@go run build/icon/gen.go app 256 internal/gui/icon-256.png
	@rm -rf build/darwin/reroute.iconset && mkdir -p build/darwin/reroute.iconset
	@for s in 16 32 128 256 512; do \
		go run build/icon/gen.go app $$s build/darwin/reroute.iconset/icon_$${s}x$${s}.png; \
		go run build/icon/gen.go app $$((s*2)) build/darwin/reroute.iconset/icon_$${s}x$${s}@2x.png; \
	done
	@iconutil -c icns build/darwin/reroute.iconset -o build/darwin/reroute.icns && rm -rf build/darwin/reroute.iconset
	@# macOS 26 draws the Dock icon from AppIcon.icon, light and dark (Xcode 26's actool);
	@# the compiled Assets.car is kept in the tree so a release needn't have it
	@go run build/icon/gen.go glyph 1024 build/darwin/AppIcon.icon/Assets/reroute.png
	@rm -rf build/darwin/actool && mkdir -p build/darwin/actool
	@xcrun actool build/darwin/AppIcon.icon --compile build/darwin/actool --platform macosx \
		--minimum-deployment-target 11.0 --app-icon AppIcon --output-partial-info-plist build/darwin/actool/partial.plist >/dev/null
	@mv build/darwin/actool/Assets.car build/darwin/Assets.car && rm -rf build/darwin/actool

release: check-release-version
ifeq ($(shell uname -s),Darwin)
	@$(MAKE) --no-print-directory release-macos VERSION=$(VERSION)
else
ifeq ($(shell uname -s),Linux)
	@$(MAKE) --no-print-directory release-linux VERSION=$(VERSION)
else
	@$(MAKE) --no-print-directory release-windows VERSION=$(VERSION)
endif
endif

check-release-version:
	@node build/release.mjs validate-version "$(VERSION)" >/dev/null

release-macos: check-release-version
	@status=$$(git status --porcelain) && test -z "$$status" || { printf '%s\n' 'Build Mac releases from a clean checkout' >&2; exit 1; }
	@for arch in arm64 amd64; do \
		CGO_ENABLED=1 GOOS=darwin GOARCH=$$arch VERSION=$(VERSION) bash build/package-macos.sh || exit 1; \
	done
	@bash build/verify-macos.sh dist "$(patsubst v%,%,$(VERSION))" "$(BUILD_REVISION)"

release-checksums:
	@node build/release.mjs checksums dist

release-verify:
	@node build/release.mjs verify dist

release-test:
	node --test build/release.test.mjs

# The desktop app for Windows: the system WebView2 needs no cgo, so both
# arches cross-compile. Linked as a GUI program (no console window), with
# the icon, version and a DPI-aware manifest from build/windows.
WINVER = $(shell echo $(VERSION) | sed -E 's/^v//; s/[^0-9.].*//')
release-windows: check-release-version
	@mkdir -p dist
	@go run github.com/tc-hib/go-winres@v0.3.3 make --in build/windows/winres.json --arch amd64,arm64 --out rsrc \
		--file-version "$(or $(WINVER),0.0.0)" --product-version "$(or $(WINVER),0.0.0)"
	@for arch in amd64 arm64; do \
		echo "  windows/$$arch (app)"; \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch go build -tags production -trimpath -ldflags="$(LDFLAGS) -H windowsgui" -o dist/reroute-windows-$$arch.exe . || exit 1; \
	done; rm -f rsrc_windows_*.syso

# The desktop app for Linux links GTK 3 and WebKitGTK 4.1 through cgo, so it
# is built natively, one arch per machine.
release-linux: check-release-version
	@mkdir -p dist
	@echo "  linux/$(shell go env GOARCH) (app)"
	@go build -tags "$(TAGS)" -trimpath -ldflags="$(LDFLAGS)" -o dist/reroute-linux-$(shell go env GOARCH) .

clean:
	rm -rf reroute reroute.exe reRoute.app reroute-dev reroute-dev-backend reroute-dev.new reroute-dev-backend.new dist rsrc_windows_*.syso

# Development: the UI is served from internal/gui/assets and the window
# reloads itself when a file there is saved. With fswatch installed, the
# windows stay up and a Go change rebuilds and restarts only the backend
# behind them (build/dev.sh); without it, dev-once runs the app as one
# process. Uses its own ports so a running reroute keeps serving the agents.
DEV_ADDR ?= 127.0.0.1:8787
DEV_UI ?= 127.0.0.1:8786
DEV_BACKEND ?= 127.0.0.1:3428
DEV_CONTROL ?= 127.0.0.1:3429
dev:
	@if command -v fswatch >/dev/null; then \
	  REROUTE_ADDR=$(DEV_ADDR) REROUTE_DEV_UI=$(DEV_UI) REROUTE_DEV_BACKEND=$(DEV_BACKEND) REROUTE_DEV_CONTROL=$(DEV_CONTROL) build/dev.sh; \
	else $(MAKE) --no-print-directory dev-once; fi

dev-once:
	@go build -tags dev -o reroute-dev . && echo "  reroute-dev · UI from internal/gui/assets, reload on save · gateway $(DEV_ADDR)"
	@REROUTE_ADDR=$(DEV_ADDR) REROUTE_DEV_UI=$(DEV_UI) ./reroute-dev app
