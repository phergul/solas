# Solas

Linux Steam Proton launch and graphics mod manager

## Install

Requires `gtk4` and `libadwaita`. Download a release archive (`amd64` or `arm64`) from the [releases page](https://github.com/phergul/solas/releases):

```bash
tar -xzf solas-<version>-linux-<arch>.tar.gz
cp -r solas-<version>-linux-<arch>/bin solas-<version>-linux-<arch>/share ~/.local/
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
