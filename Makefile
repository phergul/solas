.PHONY: ui build run scan test lint clean

ui:
	blueprint-compiler compile internal/ui/blueprint/window.blp --output internal/ui/blueprint/window.ui

build: ui
	CGO_ENABLED=0 go build -o bin/solas ./cmd/solas

run: build
	./bin/solas

scan: build
	./bin/solas scan

test: ui
	CGO_ENABLED=0 go test ./...

lint: ui
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go fix -diff ./...

clean:
	rm -rf bin internal/ui/blueprint/*.ui
