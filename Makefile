.PHONY: ui build run scan test lint clean

ui:
	blueprint-compiler batch-compile internal/ui/blueprint internal/ui/blueprint internal/ui/blueprint/*.blp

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
