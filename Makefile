NAME    := kanidm-admin
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# -tags tui puts the terminal backend into the same binary as the window.
TAGS            := tui
LDFLAGS         := -X main.version=$(VERSION)
WINDOWS_LDFLAGS := -H=windowsgui

# darwin builds are shipped as zipped .app bundles (APP_ID turns that on)
PLATFORMS := linux/amd64 windows/amd64 darwin/arm64 darwin/amd64
APP_ID    := io.github.demicloud.kanidm-admin
APP_ICON  := build/$(NAME).png

# Where `make deploy` copies test builds
DEPLOY_DIR ?= /mnt/d/tools/kanidm-admin

.DEFAULT_GOAL := help
.PHONY: build windows run tui deploy fmt vet test compat

build: ## Build for this host -> build/
	mkdir -p build
	CGO_ENABLED=0 go build -tags $(TAGS) -ldflags "$(LDFLAGS)" -o build/$(NAME) ./cmd/$(NAME)

windows: ## Cross-compile for windows/amd64 -> build/
	mkdir -p build
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags $(TAGS) -ldflags "$(LDFLAGS) -H=windowsgui" \
		-o build/$(NAME).exe ./cmd/$(NAME)

run: build ## Build and open the window
	build/$(NAME)

tui: build ## Build and run in the terminal
	DEMIGLASS_BACKEND=tui build/$(NAME)

deploy: build windows ## Copy linux + windows builds to DEPLOY_DIR for testing
	mkdir -p $(DEPLOY_DIR)
	# a running binary can be renamed but not overwritten: move the old one aside
	for f in $(NAME) $(NAME).exe; do \
		if [ -e $(DEPLOY_DIR)/$$f ]; then mv -f $(DEPLOY_DIR)/$$f $(DEPLOY_DIR)/$$f.old; fi; \
		cp build/$$f $(DEPLOY_DIR)/$$f; \
		rm -f $(DEPLOY_DIR)/$$f.old 2>/dev/null || true; \
	done

# release cleans build/ first, then draws the icon again
release: $(APP_ICON)

$(APP_ICON): internal/app/icon.go
	mkdir -p $(@D)
	go run ./internal/tools/icogen $@

icon: ## Rebuild the Windows .exe icon resource (needs MinGW-w64 windres)
	mkdir -p build
	go run ./internal/tools/icogen build/$(NAME).png
	go run github.com/DemiCloud/DemiGlass/cmd/mkico -sizes 16,24,32,48,64,256 -o build/$(NAME).ico build/$(NAME).png
	echo '1 ICON "build/$(NAME).ico"' > build/$(NAME).rc
	x86_64-w64-mingw32-windres -O coff -i build/$(NAME).rc -o cmd/$(NAME)/rsrc_windows_amd64.syso

fmt: ## Format the sources
	gofmt -w cmd internal

vet: ## Run go vet (with and without the tui tag)
	go vet ./...
	go vet -tags $(TAGS) ./...

test: ## Run the tests
	go test -tags $(TAGS) ./...

screenshots: ## Redraw the README pictures against a dummy server
	mkdir -p docs/screenshots
	SCREENSHOT_DIR=$(CURDIR)/docs/screenshots go test -count=1 -tags $(TAGS) -run TestScreenshots ./internal/app

VERSIONS ?= 1.12.4 1.11.2 1.10.5 1.9.4 1.8.6

compat: ## Test against throwaway Kanidm servers on loopback (downloads them)
	scripts/compat.sh $(VERSIONS)

# help, release (binaries, SBOMs, checksums) and clean
DEMIBASE := github.com/DemiCloud/DemiBase
include $(shell go mod download $(DEMIBASE) && go list -m -f '{{.Dir}}' $(DEMIBASE))/mk/release.mk
