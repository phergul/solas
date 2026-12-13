.DEFAULT_GOAL := help
.PHONY: help ui build run scan test lint clean

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "; printf "Usage: make <target>\n\nTargets:\n"} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

ui: ## Compile Blueprint UI files
	blueprint-compiler batch-compile internal/ui/blueprint internal/ui/blueprint internal/ui/blueprint/*.blp

build: ui ## Compile Blueprint UI and build bin/solas
	CGO_ENABLED=0 go build -o bin/solas ./cmd/solas

run: build ## Build and launch the GUI
	./bin/solas

scan: build ## Build and scan installed Steam games
	./bin/solas scan

test: ui ## Run Go tests
	CGO_ENABLED=0 go test ./...

lint: ui ## Run go vet and go fix -diff
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go fix -diff ./...

clean: ## Remove build artifacts and compiled UI files
	rm -rf bin internal/ui/blueprint/*.ui
