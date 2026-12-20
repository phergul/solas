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

## CLI Config Subcommand

Add a `solas config` CLI subcommand to inspect and toggle per-game tweaks, mods, extra env vars, and extra args headlessly without editing `~/.config/solas/games/<appid>.json` by hand.

## Additional Mod Providers and Alternate Roots

Extend the `internal/apply` `ModProvider` registry and `FileRoot` scopes (`InstallDir`, `PrefixPath`) to support additional non-proxy or prefix-level mods such as DLSS Swapper (`nvngx_dlss.dll`) and custom DXVK/VKD3D builds.
