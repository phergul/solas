# Solas

Linux Steam Proton launch and graphics mod manager

## Development Prerequisites

- go
- gtk4
- libadwaita
- blueprint-compiler

## Commands

```bash
make build   # compile Blueprint UI and build bin/solas
make test    # compile Blueprint UI and run go test ./...
make lint    # compile Blueprint UI and run go vet and go fix -diff
make run     # build and launch GUI
make scan    # build and scan installed Steam games
```

