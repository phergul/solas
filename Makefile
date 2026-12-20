APP_ID  := io.github.phergul.Solas
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
ifeq ($(VERSION),)
VERSION := dev
endif

PREFIX     ?= $(HOME)/.local
LIBEXECDIR ?= $(PREFIX)/libexec
DESTDIR    ?=

BASE_LDFLAGS := -s -w -X github.com/phergul/solas/internal/app.Version=$(VERSION)
LDFLAGS      := $(BASE_LDFLAGS) -X main.defaultLibexecDir=$(LIBEXECDIR)
GOBUILD      := CGO_ENABLED=0 go build -trimpath -buildvcs=false

DIST_ARCHES := amd64 arm64

.DEFAULT_GOAL := help
.PHONY: help ui build-cli build completions run scan fmt test lint validate install uninstall dist clean

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "; printf "Usage: make <target>\n\nTargets:\n"} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-11s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

ui: ## Compile Blueprint UI files
	blueprint-compiler batch-compile internal/ui/blueprint internal/ui/blueprint internal/ui/blueprint/*.blp

build-cli: ## Build bin/solas CLI binary
	$(GOBUILD) -ldflags "$(LDFLAGS)" -o bin/solas ./cmd/solas

build: build-cli ui ## Compile Blueprint UI and build bin/solas and bin/solas-gui
	$(GOBUILD) -ldflags "$(BASE_LDFLAGS)" -o bin/solas-gui ./cmd/solas-gui

completions: build-cli ## Generate bash, zsh, and fish shell completions in bin/completions/
	mkdir -p bin/completions
	./bin/solas completion bash > bin/completions/solas.bash
	./bin/solas completion zsh > bin/completions/_solas
	./bin/solas completion fish > bin/completions/solas.fish

run: build ## Build and launch the GUI
	./bin/solas

scan: build-cli ## Build and scan installed Steam games
	./bin/solas scan

fmt: ## Format Go source files with gofmt
	gofmt -s -w .

test: ui ## Run Go tests
	CGO_ENABLED=0 go test ./...

lint: ui ## Run gofmt check, go vet, and go fix -diff
	@unformatted="$$(gofmt -s -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files (run 'make fmt'):"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go fix -diff ./...

validate: ## Validate desktop entry and AppStream metainfo
	desktop-file-validate data/$(APP_ID).desktop
	appstreamcli validate --no-net data/$(APP_ID).metainfo.xml

install: build completions ## Install binaries, desktop files, icon, and shell completions
	install -Dm755 bin/solas $(DESTDIR)$(PREFIX)/bin/solas
	install -Dm755 bin/solas-gui $(DESTDIR)$(LIBEXECDIR)/solas-gui
	install -Dm644 data/$(APP_ID).desktop $(DESTDIR)$(PREFIX)/share/applications/$(APP_ID).desktop
	install -Dm644 data/$(APP_ID).metainfo.xml $(DESTDIR)$(PREFIX)/share/metainfo/$(APP_ID).metainfo.xml
	install -Dm644 data/icons/hicolor/scalable/apps/$(APP_ID).svg $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/$(APP_ID).svg
	install -Dm644 bin/completions/solas.bash $(DESTDIR)$(PREFIX)/share/bash-completion/completions/solas
	install -Dm644 bin/completions/_solas $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_solas
	install -Dm644 bin/completions/solas.fish $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/solas.fish
	@if [ -z "$(DESTDIR)" ]; then \
		if command -v update-desktop-database >/dev/null 2>&1; then \
			update-desktop-database "$(PREFIX)/share/applications" >/dev/null 2>&1 || true; \
		fi; \
		if command -v gtk-update-icon-cache >/dev/null 2>&1; then \
			gtk-update-icon-cache -q -t -f "$(PREFIX)/share/icons/hicolor" >/dev/null 2>&1 || true; \
		fi; \
	fi

uninstall: ## Remove installed files
	rm -f $(DESTDIR)$(PREFIX)/bin/solas
	rm -f $(DESTDIR)$(LIBEXECDIR)/solas-gui
	rm -f $(DESTDIR)$(PREFIX)/share/applications/$(APP_ID).desktop
	rm -f $(DESTDIR)$(PREFIX)/share/metainfo/$(APP_ID).metainfo.xml
	rm -f $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/$(APP_ID).svg
	rm -f $(DESTDIR)$(PREFIX)/share/bash-completion/completions/solas
	rm -f $(DESTDIR)$(PREFIX)/share/zsh/site-functions/_solas
	rm -f $(DESTDIR)$(PREFIX)/share/fish/vendor_completions.d/solas.fish

dist: ui completions ## Build release tarballs and SHA256SUMS in dist/
	rm -rf dist
	@set -e; for arch in $(DIST_ARCHES); do \
		name=solas-$(VERSION)-linux-$$arch; \
		root=dist/$$name; \
		echo "==> $$name"; \
		GOOS=linux GOARCH=$$arch $(GOBUILD) -ldflags "$(BASE_LDFLAGS)" -o $$root/bin/solas ./cmd/solas; \
		GOOS=linux GOARCH=$$arch $(GOBUILD) -ldflags "$(BASE_LDFLAGS)" -o $$root/libexec/solas-gui ./cmd/solas-gui; \
		install -Dm644 data/$(APP_ID).desktop $$root/share/applications/$(APP_ID).desktop; \
		install -Dm644 data/$(APP_ID).metainfo.xml $$root/share/metainfo/$(APP_ID).metainfo.xml; \
		install -Dm644 data/icons/hicolor/scalable/apps/$(APP_ID).svg $$root/share/icons/hicolor/scalable/apps/$(APP_ID).svg; \
		install -Dm644 bin/completions/solas.bash $$root/share/bash-completion/completions/solas; \
		install -Dm644 bin/completions/_solas $$root/share/zsh/site-functions/_solas; \
		install -Dm644 bin/completions/solas.fish $$root/share/fish/vendor_completions.d/solas.fish; \
		install -Dm755 scripts/install.sh $$root/install.sh; \
		install -Dm644 LICENSE README.md -t $$root; \
		tar -C dist -czf dist/$$name.tar.gz $$name; \
		rm -rf $$root; \
	done
	cd dist && sha256sum *.tar.gz > SHA256SUMS

clean: ## Remove build artifacts, dist/, and compiled UI files
	rm -rf bin dist internal/ui/blueprint/*.ui
