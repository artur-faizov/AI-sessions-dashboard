GO ?= go
DIST := dist
NODE_IMAGE ?= node:22-alpine

# name:os:arch triples for the cross-compile matrix
TARGETS := lin-x64:linux:amd64 lin-arm64:linux:arm64 \
           mac-darwin:darwin:arm64 \
           :windows:amd64

GOOS := $(shell $(GO) env GOOS)
GOARCH := $(shell $(GO) env GOARCH)

ifeq ($(GOOS),linux)
  ifeq ($(GOARCH),amd64)
    HOST_NAME := lin-x64
  else
    HOST_NAME := lin-arm64
  endif
else ifeq ($(GOOS),darwin)
  ifeq ($(GOARCH),arm64)
    HOST_NAME := mac-darwin
  else
    HOST_NAME := mac-darwin-amd64
  endif
else ifeq ($(GOOS),windows)
  HOST_NAME := windows
endif

ifeq ($(GOOS),windows)
  HOST_OUT := $(DIST)/dashboard.exe
else
  HOST_OUT := $(DIST)/dashboard-$(HOST_NAME)
endif

# installers' version: the one in the code unless given (VERSION=1.2.3)
VERSION ?= $(shell sed -n 's/^var Version = "\(.*\)"/\1/p' src/dashboard/run.go)

LDFLAGS := -trimpath -ldflags "-s -w"
# The installed Windows app: no console, its own window, one instance (src/winapp).
# The winapp tag keeps WebView2 out of the plain dashboard.exe (CLI, IDE plugin).
WINAPP_FLAGS := -trimpath -tags winapp -ldflags "-s -w -H windowsgui"

.PHONY: build build-all idea-plugin linux-deb mac-app mac-app-zip mac-app-install windows-app windows-installer test dev clean copilot-otel-enable copilot-otel-status copilot-otel-disable

build:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $(HOST_OUT) ./cmd/dashboard
	@echo "Built $(HOST_OUT)"

build-all:
	@mkdir -p $(DIST)
	@for t in $(TARGETS); do \
		name=$${t%%:*}; rest=$${t#*:}; os=$${rest%%:*}; arch=$${rest#*:}; \
		out=$(DIST)/dashboard-$$name; \
		[ "$$os" = windows ] && out=$(DIST)/dashboard.exe; \
		echo "Building $$out (GOOS=$$os GOARCH=$$arch)"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build $(LDFLAGS) -o $$out ./cmd/dashboard || exit 1; \
	done

# JetBrains IDE plugin zip with all four binaries in its bin/:
# idea-plugin/build/distributions/ai-sessions-dashboard-<version>.zip (needs a JDK 17+)
idea-plugin: build-all
	cd idea-plugin && ./gradlew buildPlugin

# Debian/Ubuntu packages (app-menu entry + icon) from the Linux binaries:
# dist/ai-sessions-dashboard_<VERSION>_{amd64,arm64}.deb (needs dpkg-deb; rsvg-convert adds a PNG icon)
linux-deb: build-all
	@bash scripts/linux-deb.sh $(DIST)/dashboard-lin-x64 amd64 $(or $(VERSION),0.0.0) $(DIST)
	@bash scripts/linux-deb.sh $(DIST)/dashboard-lin-arm64 arm64 $(or $(VERSION),0.0.0) $(DIST)

# macOS .app wrapper (for Finder/Dock); install copies it to ~/Applications
mac-app: build
	@bash scripts/macos-app.sh $(HOST_OUT) $(DIST)

# Zipped .app for the release and the Homebrew cask: dist/ai-sessions-dashboard-mac.zip
mac-app-zip: mac-app
	cd $(DIST) && rm -f ai-sessions-dashboard-mac.zip && ditto -c -k --keepParent "AI Sessions Dashboard.app" ai-sessions-dashboard-mac.zip

mac-app-install: mac-app
	@mkdir -p $(HOME)/Applications
	rm -rf "$(HOME)/Applications/AI Sessions Dashboard.app"
	cp -R "$(DIST)/AI Sessions Dashboard.app" $(HOME)/Applications/
	@echo "Installed ~/Applications/AI Sessions Dashboard.app — drag it to the Dock"

# Windows setup (per-user, Start-menu shortcut, uninstaller): needs NSIS's makensis
# (apt-get install nsis / brew install makensis).

# The app exe alone (try it without installing): dist/windows-app/dashboard.exe.
# Its own folder: dist/dashboard.exe stays the console build the release and
# the IDE plugin ship.
windows-app:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build $(WINAPP_FLAGS) -o $(DIST)/windows-app/dashboard.exe ./cmd/dashboard

windows-installer: windows-app
	makensis -V2 -DVERSION=$(VERSION) -DEXE=$(CURDIR)/$(DIST)/windows-app/dashboard.exe \
		-DOUTFILE=$(CURDIR)/$(DIST)/ai-sessions-dashboard-setup.exe scripts/windows-installer.nsi
	@echo "Built $(DIST)/ai-sessions-dashboard-setup.exe ($(VERSION))"

# JS tests run in a node docker image (no local node needed); override: make test NODE_IMAGE=node:24-alpine
test:
	$(GO) test ./...
	docker run --rm -v $(CURDIR):/app -w /app $(NODE_IMAGE) \
		node --test test/*.test.mjs

dev:
	$(GO) run ./cmd/dashboard -dev

clean:
	rm -rf dist build idea-plugin/build
# Copilot OpenTelemetry export (full token usage for --provider copilot).
# DEPRECATED: the Copilot integration is no longer developed; kept as is.
# Override the file with: make copilot-otel-enable COPILOT_OTEL_PATH=/abs/path.jsonl
copilot-otel-enable:
	@COPILOT_OTEL_PATH="$(COPILOT_OTEL_PATH)" bash scripts/copilot-otel.sh enable

copilot-otel-status:
	@COPILOT_OTEL_PATH="$(COPILOT_OTEL_PATH)" bash scripts/copilot-otel.sh status

copilot-otel-disable:
	@COPILOT_OTEL_PATH="$(COPILOT_OTEL_PATH)" bash scripts/copilot-otel.sh disable
