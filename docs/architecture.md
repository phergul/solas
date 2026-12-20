# Architecture

## Binary Modes

Two `CGO_ENABLED=0` Go binaries keep GTK4/Libadwaita out of the launch-wrapper and CLI startup path:
- `bin/solas` (`cmd/solas`): headless CLI (`scan`, `preview`, `apply`, `restore`, `hook`, `unhook`, `shaders`) and `<2ms` Steam launch wrapper (`solas run -- %command%`, `syscall.Exec`). Invoking `solas` with no arguments execs `solas-gui`.
- `libexec/solas-gui` (`cmd/solas-gui`): GTK4 / Libadwaita GUI.

## Domains

| Domain | Scope | Mutates |
| :--- | :--- | :--- |
| **Discovery & Inspection** | Steam libraries, artwork, `compatdata`, PE binary analysis, Linux host probe | Nothing (read-only) |
| **Catalog & Artifacts** | Remote manifests (`EffectPackages.ini`, RenoDX/Luma indices, GitHub releases), ReShade/OptiScaler/Special K/Luma/shader pack/`d3dcompiler_47` fetch, SHA256 verify, extract | `~/.cache/solas/`, `~/.local/share/solas/shaders/` |
| **Game Files & DLL Injection** | Mod provider registry, proxy chaining, `OptiScaler.ini` / `ReShade.ini` / Special K `<proxy>.ini` patching, subpath deployment, atomic backup, drift detection & restore | Game install dir, `~/.local/share/solas/backups/` |
| **Wine / Proton Prefix** | `user.reg` `[Software\\Wine\\DllOverrides]`, prefix AppData configs (e.g. UE `Engine.ini`) | `compatdata/<appid>/pfx/` |
| **Launch Environment & Wrappers** | HDR/Proton env vars, `gamescope`/`gamemoderun`/`mangohud`, extra game args | Nothing (runtime `execve`) |
| **Launcher / Compatibility Integration** | `localconfig.vdf` `LaunchOptions` hook or `compatibilitytools.d` wrapper | Steam config (explicit user action) |

Glue:
- **Desired State (`internal/config`):** Per-game switches in `~/.config/solas/games/<appid>.json`.
- **Planner (`internal/planner`):** Pure function `(GameConfig, GameAnalysis, CatalogMatch) -> Plan` shared by UI preview, `apply`, and `runner`.

## Package Layout

```text
cmd/solas/                  # Headless CLI (Cobra), Steam run wrapper, and solas-gui exec handoff
cmd/solas-gui/main.go       # GTK4 / Libadwaita GUI entrypoint and UI action wiring
data/                       # .desktop, AppStream metainfo, hicolor app icon
internal/
├── app/                    # Shared CLI/GUI orchestration (version, scan, plan prep, backup manager)
├── steam/                  # Steam paths, VDF/ACF scanning, artwork, compatdata, hooks
├── inspect/                # PE analysis (debug/pe), engine/upscaler/anti-cheat detection
├── host/                   # Wayland/X11, GPU vendor, schema-driven host tool probes
├── catalog/                # Remote manifest & RenoDX index
├── fetch/                  # HTTP download, SHA256 verification, zip/.7z extraction
├── tweaks/                 # Embedded JSON tweak schema, validation, and registry
├── config/                 # XDG JSON read/write/delete
├── planner/                # Pure DLL chain + tweak evaluation + env/wrapper plan builder
├── apply/                  # Transactional file deploy/restore, INI & user.reg edits
├── runner/                 # Steam launch wrapper (syscall.Exec)
└── ui/                     # GTK4 / Libadwaita shell + Blueprint .blp + style.css
```

## XDG Paths

```text
~/.config/solas/config.json           # Global preferences
~/.config/solas/steam_hooks.json      # Saved pre-hook Steam LaunchOptions for symmetric unhook
~/.config/solas/games/<appid>.json    # Per-game desired state
~/.local/share/solas/backups/<appid>/ # Backed-up originals + applied file manifest
~/.local/share/solas/shaders/         # Shared ReShade shaders/textures + installed.json manifest
~/.local/state/solas/solas.log        # Structured application log (rotates to solas.log.1)
~/.cache/solas/downloads/             # Verified downloaded archives & DLLs
~/.cache/solas/catalog.json           # Cached remote manifest & RenoDX index
```

## Approved Dependencies

- `codeberg.org/puregotk/puregotk`: GTK4 / Libadwaita bindings (`CGO_ENABLED=0`)
- `github.com/spf13/cobra` (+ `github.com/spf13/pflag`): CLI subcommands, flag parsing, and shell completions (`solas run` fast-paths before Cobra init)
- `github.com/bodgit/sevenzip`: Pure-Go `.7z` extraction (OptiScaler, Special K)
- `github.com/andygrunwald/vdf`: Read-only Steam VDF/ACF parsing
- `golang.org/x/sync/errgroup`: Bounded concurrent scans and downloads

Stdlib-only by rule:
- `debug/pe` (binary inspection), `archive/zip` (ReShade `.exe` and Luma `.zip` extraction), `net/http`, `crypto/sha256`, `encoding/json`, `log/slog`, `syscall`.
- Custom surgical line-preserving editors for `localconfig.vdf`, `.ini`, and Wine `user.reg`.
- TTY-aware ANSI styling (`cmd/solas/style.go`) without third-party TUI/styling libraries.
