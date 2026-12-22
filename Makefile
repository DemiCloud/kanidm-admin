NAME    := kanidm-admin
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# -tags tui puts the terminal backend into the same binary as the window.
TAGS            := tui
LDFLAGS         := -X main.version=$(VERSION)
RELEASE_LDFLAGS := -s -w $(LDFLAGS)

# Target platforms for `make release`
PLATFORMS := linux/amd64 windows/amd64

# Where `make deploy` copies test builds
DEPLOY_DIR ?= /mnt/d/tools/kanidm-admin

.PHONY: help build windows run tui deploy fmt vet test release clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  %-10s %s\n", $$1, $$2}'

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

release: clean ## Stripped, trimpath builds + checksums -> dist/
	mkdir -p dist
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; gui=; \
		if [ $$os = windows ]; then ext=.exe; gui=-H=windowsgui; fi; \
		echo "  $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -tags $(TAGS) \
			-ldflags "$(RELEASE_LDFLAGS) $$gui" -o dist/$(NAME)_$${os}_$${arch}$$ext ./cmd/$(NAME); \
	done
	cd dist && sha256sum * > checksums.txt

clean: ## Remove build/ and dist/
	rm -rf build dist
