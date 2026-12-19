# Solas

Linux Steam Proton launch and graphics mod manager

## Usage

Requires `gtk4` and `libadwaita`.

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

- go
- gtk4
- libadwaita
- blueprint-compiler

## Commands

Run `make` to list all available commands:

```bash
make
```
