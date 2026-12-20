# Solas

Linux Steam Proton launch and graphics mod manager.

## Usage

Requires `gtk4` and `libadwaita` for the GUI (`solas-gui`).

### Install / Update

```bash
curl -fsSL https://raw.githubusercontent.com/phergul/solas/main/scripts/install.sh | sh
```

### Uninstall

```bash
curl -fsSL https://raw.githubusercontent.com/phergul/solas/main/scripts/install.sh | sh -s -- --uninstall
```

### Manual Release Archive

Download a release archive (`amd64` or `arm64`) from the [releases page](https://github.com/phergul/solas/releases), extract it, and run the bundled installer:

```bash
tar -xzf solas-<version>-linux-<arch>.tar.gz
./solas-<version>-linux-<arch>/install.sh
```

## Development Prerequisites

- `go`
- `gtk4`
- `libadwaita`
- `blueprint-compiler`
- `desktop-file-utils` and `appstream` (for `make validate`)

## Commands

Run `make` to list all available targets. Common verification targets:

```bash
make build      # Compile Blueprint UI and build bin/solas and bin/solas-gui
make fmt        # Format Go source files with gofmt
make test       # Run headless Go tests
make lint       # Run gofmt check, go vet, and go fix -diff
make validate   # Validate .desktop and AppStream metainfo files
```
