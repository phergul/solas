# Future Ideas

Deferred design concepts to revisit if Solas's scope grows.

## User Drop-In Tweak Schemas

Load optional user-defined tweak registries from `~/.config/solas/tweaks.d/*.json` merged on top of the embedded `internal/tweaks/tweaks.json` with deterministic conflict and override semantics.

## Non-Steam Games

Discover and manage games outside the Steam library: Steam non-Steam shortcuts (`shortcuts.vdf`), Heroic, Lutris, and Bottles.

## Proton Tool Selection

Choose the Proton version per game from the UI, and download and manage community builds (GE-Proton, Proton-CachyOS) in `compatibilitytools.d`.

## Launch Diagnostics

Record what `solas run` executed on the last launch (resolved env, wrappers, argv) for troubleshooting, and offer per-game toggles for `PROTON_LOG` and the DXVK HUD.

## Multi-Executable Target Selector

Surface top-scored executables from `inspect.Analyze` (`internal/inspect/inspect.go`) instead of discarding all but `candidates[0]` so users can pick target executables for multi-API or collection titles (e.g., BG3 DX11 vs Vulkan, Halo MCC).

## Symmetric Steam Unhook, Snap Steam Discovery, and CLI Subcommands

Add `UnhookLocalConfig` (restoring `PreviousOptions`), Snap Steam root discovery (`~/snap/steam/common/.local/share/Steam`), sidebar status badges/filters (configured, linked, applied, RenoDX match), and `solas hook` / `solas config` CLI subcommands.

## Extensible Mod Provider Registry and Subpath Manifests

Replace hardcoded provider and INI switches in `internal/apply/resolver.go` and `internal/apply/stage.go` with a provider interface and allow validated relative subpaths in `ManifestFile` to support future mods (Special K, Luma, DLSS Swapper, custom DXVK/VKD3D).

## Host Environment Info in About Dialog

Surface detected host capabilities from `host.Info` (`internal/host/host.go`: session type, GPU vendor, detected binaries, Vulkan layers, and libraries) in the `AboutDialog` (`internal/ui/about.go`, e.g. via `AdwAboutDialog` debug info) for quick environment inspection and bug-report copying.
