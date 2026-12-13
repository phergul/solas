# Solas

Linux-native graphics mod and Steam Proton launch manager built in Go (`CGO_ENABLED=0`) with GTK4 / Libadwaita (`puregotk`) and Blueprint.

## Modes

- `solas` — GTK4 / Libadwaita GUI
- `solas run -- %command%` — Steam launch wrapper (reads per-game JSON live)
- `solas scan` — Scan Steam libraries and inspect game binaries
- `solas preview <appid>` — Print effective DLL chain and launch command
- `solas apply <appid>` — Fetch/verify artifacts and atomically deploy mod files, INI edits, and Wine overrides
- `solas restore <appid>` — Remove deployed mod files and restore original files and Wine overrides from backup

## Prerequisites (Arch / CachyOS)

```bash
sudo pacman -S go gtk4 libadwaita blueprint-compiler
```

## Commands

```bash
make build   # compile Blueprint UI and build bin/solas
make test    # compile Blueprint UI and run go test ./...
make run     # build and launch GUI
make scan    # build and scan installed Steam games
```

## Docs

- [AGENTS.md](AGENTS.md) — Repo rules, boundaries, and verification commands
- [docs/architecture.md](docs/architecture.md) — Domains, package layout, XDG paths, dependencies
- [docs/steam-proton.md](docs/steam-proton.md) — Steam/Proton paths, DLL chaining matrix, HDR env vars
