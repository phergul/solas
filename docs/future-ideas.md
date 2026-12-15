# Future Ideas

Deferred design concepts to revisit if Solas's scope grows.

## Declarative Tweak Registry (Schema-Driven Runtime Options)

**Current posture:** Keep a small, curated set of built-in runtime options and rely on `ExtraEnv` / `ExtraArgs` for custom per-game overrides.

**When to revisit:** If the number of built-in Proton flags, DXVK/VKD3D env vars, GPU quirks, or wrapper toggles grows beyond a handful and maintaining them across `config`, `planner`, `window.blp`, and `controls.go` becomes repetitive.

### Approach

Split preferences into two tiers:

1. **Bespoke core features (stay typed + in Blueprint):** HDR Mode, Gamescope (`Adw.ExpanderRow` + sub-options), and Graphics Mods (ReShade / RenoDX / OptiScaler DLL chaining, INI edits, backups).
2. **Schema-driven runtime tweaks:** Env vars, Proton flags, and simple wrappers defined once in a compiled-in Go registry (or `//go:embed` JSON to keep `solas run` under `<2ms`).

### Schema Fields

| Field | Purpose |
|---|---|
| `ID`, `Group`, `Title`, `Subtitle` | Stable key, target `Adw.PreferencesGroup`, and UI labels |
| `Kind`, `Options` | Widget type (`Bool` → `SwitchRow`, `Enum` → `ComboRow`, `Int` → `SpinRow`, `String` → `EntryRow`) |
| `Env`, `Wrapper`, `WrapperPriority` | Emitted environment variables and deterministic wrapper ordering |
| `RequiresTool`, `RequiresSession`, `PreferredGPU`, `AppliesToNative` | Host/game gating and soft hints |
| `ImpliedBy`, `Requires` | Declarative dependency rules (effective value, lock state, and reason subtitle) |

### Layer Integration

- **`internal/config`:** Store registry-backed options in a single map on `GameConfig` (e.g. `Tweaks map[string]string`), migrating legacy top-level fields in `Normalize()`.
- **`internal/planner`:** Apply active tweaks in one loop and expose a pure `EvaluateControls(cfg, hostInfo, analysis)` helper returning `{EffectiveValue, Locked, LockReason, Available, UnavailableReason}` per option ID so implication logic lives in one place.
- **`internal/ui`:** Keep group containers in `window.blp` and generate/bind tweak rows dynamically from the registry, applying `EvaluateControls` in a single pass while preserving user-explicit values separately from locked effective states.

## Non-Steam Games

Discover and manage games outside the Steam library: Steam non-Steam shortcuts (`shortcuts.vdf`), Heroic, Lutris, and Bottles.

## Proton Tool Selection

Choose the Proton version per game from the UI, and download and manage community builds (GE-Proton, Proton-CachyOS) in `compatibilitytools.d`.

## Steam Update Drift Detection

Detect when a Steam update or file verification removes or overwrites deployed mod files by comparing the backup manifest against the game directory, then flag the game and offer to re-apply.

## Launch Diagnostics

Record what `solas run` executed on the last launch (resolved env, wrappers, argv) for troubleshooting, and offer per-game toggles for `PROTON_LOG` and the DXVK HUD.

## Multi-Executable Target Selector

Surface top-scored executables from `inspect.Analyze` (`internal/inspect/inspect.go`) instead of discarding all but `candidates[0]` so users can pick target executables for multi-API or collection titles (e.g., BG3 DX11 vs Vulkan, Halo MCC).

## Symmetric Steam Unhook, Snap Steam Discovery, and CLI Subcommands

Add `UnhookLocalConfig` (restoring `PreviousOptions`), Snap Steam root discovery (`~/snap/steam/common/.local/share/Steam`), sidebar status badges/filters (configured, linked, applied, RenoDX match), and `solas hook` / `solas config` CLI subcommands.

## Extensible Mod Provider Registry and Subpath Manifests

Replace hardcoded provider and INI switches in `internal/apply/resolver.go` and `internal/apply/stage.go` with a provider interface and allow validated relative subpaths in `ManifestFile` to support future mods (Special K, Luma, DLSS Swapper, custom DXVK/VKD3D).
