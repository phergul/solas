# Mod Providers & Chaining

Contract reference for `internal/apply` mod providers, subpath backup manifests, and `internal/planner` 5-mod chaining rules.

## ModProvider Interface (`internal/apply`)

`internal/planner` is pure and emits deterministic `planner.PlannedFile` entries, `WINEDLLOVERRIDES`, `INIEdits`, env vars, and warnings. `internal/apply.Registry` groups `Plan.AllFiles()` by canonical lowercase provider ID and delegates artifact download, archive extraction, and config patching to registered `ModProvider` implementations.

```go
type ConfigFormat string

const (
	ConfigINI          ConfigFormat = "ini"
	ConfigTemplateOnly ConfigFormat = "template"
)

type ConfigPatch struct {
	Format       ConfigFormat
	TemplatePath string
	Settings     []INISetting
}

type ResolvedFile struct {
	RelPath  string
	SrcPath  string       // verified cached artifact path; empty for generated-only config or inline content
	Content  []byte       // optional inline bytes when SrcPath == "" and Config == nil
	Provider string       // canonical lowercase provider ID
	Role     string       // primary-proxy, alt-proxy, chained, companion, dependency, addon, spoofing, ini, asset
	Mutable  bool         // presence-only drift check when true (runtime-rewritten configs)
	Config   *ConfigPatch // non-nil when file is surgically patched or seeded from a template
}

type ResolveContext struct {
	Arch        inspect.Arch
	Plan        planner.Plan
	ShadersDir  string
	RenoDXMatch *catalog.RenoDXMatch
	LumaMatch   *catalog.LumaMatch
	Overrides   map[string]string
}

type ModProvider interface {
	ID() string
	DisplayName() string
	Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error)
	VersionKey(rctx ResolveContext) string
}
```

## Built-In Providers

Registered by `apply.NewDefaultRegistry(opts)`:

| Provider ID | Implementation | Input (`PlannedFile`) | Output (`[]ResolvedFile`) |
| :--- | :--- | :--- | :--- |
| `reshade` | `ReShadeProvider` (`Addon: false`) | Primary proxy or chained DLL (root or `PlugIns/ThirdParty/ReShade/ReShade{64,32}.dll`) | Extracted `ReShade64.dll`/`ReShade32.dll` + `ReShade.ini` (`ConfigINI`, `Mutable: true`) |
| `reshade-addon` | `ReShadeProvider` (`Addon: true`) | Primary proxy or chained DLL | Extracted Addon `ReShade64.dll`/`ReShade32.dll` + `ReShade.ini` (`ConfigINI`, `Mutable: true`) |
| `renodx` | `RenoDXProvider` | Matched `.addon64`/`.addon32` | Verified addon binary at planned `RelPath` |
| `luma` | `LumaProvider` | Matched `.zip` release asset | Extracted `.addon`/`.addon64` + allowlisted upscaler companion DLLs (`amd_fidelityfx_*`, `libxess*`, `libxell.dll`, `nvngx_dlss*`) and `Luma/` compiler DLLs (`Luma/d3dcompiler_47.dll`, `Luma/dxcompiler.dll`, `Luma/dxil.dll`) + validated shader/asset subpaths (strips bundled root `dxgi.dll`, `ReShade*.dll`, `ReShade.ini`, root `d3dcompiler_47.dll`, and `Licenses/`/`Docs/` dirs) |
| `optiscaler` | `OptiScalerProvider` | Primary/alt proxy + optional `nvapi64.dll` | Main DLL + companion DLLs (`libxess*`, `amd_fidelityfx_*`) + optional `nvapi64.dll` + `OptiScaler.ini` (`ConfigINI`, `Mutable: true`) + optional `fakenvapi.ini` (`ConfigTemplateOnly`, `Mutable: true`) |
| `specialk` | `SpecialKProvider` | Primary proxy (`dxgi.dll`, `d3d11.dll`, `d3d9.dll`, `opengl32.dll`) | `SpecialK64.dll`/`SpecialK32.dll` + dynamic `<proxy_stem>.ini` (`ConfigINI`, `Mutable: true`, with `[Import.ReShade64]`/`[Import.ReShade32]` when chained) |
| `d3dcompiler_47` | `D3DCompilerProvider` | `d3dcompiler_47.dll` | Verified architecture-matched `d3dcompiler_47.dll` |

## 5-Mod Chaining and Conflict Matrix

Primary proxy (`<primary>`) defaults to `dxgi.dll` (`d3d9.dll` for DX9-only, `opengl32.dll` for OpenGL-only). All five graphics mods (`Special K`, `OptiScaler`, `ReShade`, `RenoDX`, `Luma`) chain without `dxgi.dll` collisions:

| Active Combination | Primary Proxy (`<primary>`) | Secondary / Chained Files | Config Patches | `WINEDLLOVERRIDES` | Warnings |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **ReShade** (Standard or Addon) | ReShade | `d3dcompiler_47.dll` | `ReShade.ini` | `<primary>=n,b;d3dcompiler_47=n` | - |
| **RenoDX** or **Luma** (with or without ReShade toggle) | ReShade Addon | `d3dcompiler_47.dll`, addon(s) (+ Luma shader subpaths and upscaler companion DLLs) | `ReShade.ini` (addons enabled) | `<primary>=n,b;d3dcompiler_47=n` | Warn if both RenoDX and Luma are enabled; warn if prefix `msvcp140.dll` < 14.40 |
| **OptiScaler** only | OptiScaler (or `winmm.dll` if alt proxy) | Optional `nvapi64.dll` (DLSS spoof) | `OptiScaler.ini` (`LoadReshade=false`), optional `fakenvapi.ini` | `<primary\|winmm>=n,b` (+ `nvapi64=n,b`) | Warn on x86 |
| **OptiScaler** + **ReShade / RenoDX / Luma** | OptiScaler | `ReShade64.dll` (or `ReShade32.dll`), `d3dcompiler_47.dll`, addons, optional `nvapi64.dll` | `OptiScaler.ini` (`LoadReshade=true`), `ReShade.ini` | `<primary>=n,b;d3dcompiler_47=n` (+ `nvapi64=n,b`) | Same as above |
| **OptiScaler** + **ReShade / RenoDX / Luma** (Alt Proxy) | ReShade / ReShade Addon | `winmm.dll` (OptiScaler), `d3dcompiler_47.dll`, addons, optional `nvapi64.dll` | `OptiScaler.ini` (`LoadReshade=false`), `ReShade.ini` | `<primary>=n,b;winmm=n,b;d3dcompiler_47=n` (+ `nvapi64=n,b`) | Same as above |
| **Special K** only | Special K (`SpecialK64.dll`/`SpecialK32.dll`) | - | `<primary_stem>.ini` (`LoadPlugins=false`) | `<primary>=n,b` | - |
| **Special K** + **ReShade / RenoDX / Luma** | Special K | `PlugIns/ThirdParty/ReShade/ReShade64.dll` (or `ReShade32.dll`), `d3dcompiler_47.dll`, addons (+ Luma subpaths) | `<primary_stem>.ini` (`[Plugin.System] LoadPlugins=true`, `[Import.ReShade64]` -> `PlugIns\ThirdParty\ReShade\ReShade64.dll`), `ReShade.ini` | `<primary>=n,b;d3dcompiler_47=n` | Warn when paired with RenoDX/Luma (disable Special K built-in HDR/scRGB) |
| **Special K** + **OptiScaler** (with or without **ReShade / RenoDX / Luma**) | Special K | `winmm.dll` (OptiScaler), optional `nvapi64.dll`; if ReShade/RenoDX/Luma active: `PlugIns/ThirdParty/ReShade/ReShade64.dll`, `d3dcompiler_47.dll`, addons | `<primary_stem>.ini` (`[Import.ReShade64]` if ReShade active), `OptiScaler.ini` (`LoadReshade=false`), `ReShade.ini` (if active) | `<primary>=n,b;winmm=n,b` (+ `d3dcompiler_47=n`, `nvapi64=n,b`) | Same as above |

Chaining notes:
- When Special K is active alongside OptiScaler, Special K takes `<primary>` and OptiScaler chains on `winmm.dll` with `LoadReshade=false`.
- When all three (**Special K + OptiScaler + ReShade**) are active, Special K hosts ReShade via `PlugIns/ThirdParty/ReShade/ReShade64.dll` (`ReShade32.dll` on x86) so only one host loads ReShade.
- Enabling OptiScaler DLSS spoofing adds `nvapi64.dll` and `nvapi64=n,b`, and implies the `proton_nvapi` (`PROTON_ENABLE_NVAPI=1`) and `proton_force_nvapi` (`PROTON_FORCE_NVAPI=1`) tweaks.

## Subpath Manifest Contract & Safety Invariants

Backup manifests are written atomically to `~/.local/share/solas/backups/<appid>/manifest.json` (`ManifestVersion = 2`, backwards-compatible with `v1` flat manifests).

1. **Path canonicalization (`ManifestFile.RelPath`):** Validated via `safeio.NormalizeRelPath` (POSIX `/` separators only, no `\`, no leading `/`, no `..` traversal, no control characters, exact case preserved).
2. **Symlink confinement:** Target game directory reads, writes, stats, directory creation, and removals run through Go stdlib `os.OpenRoot` (`*os.Root`) anchored at `TargetDir`, rejecting symlinks that escape the game directory.
3. **Atomic backup transition:** Existing backup files (`files/*`, `user.reg.bak`) are never overwritten in place before the transition manifest is atomically committed. Backup filenames in `files/` are flat (`safeio.IsValidFilename`), using a deterministic `<sha256_prefix(relPath)>_<basename>` scheme for subpath entries to prevent collisions.
4. **Bounded empty-directory pruning:** Removing an `ActionCreated` file inside a subpath prunes empty parent directories upward strictly inside `TargetDir` using `os.Remove` (never `os.RemoveAll`).
5. **Drift semantics:** Files with `Mutable: true` (or legacy `Role == "ini"` / `Action == ActionPatched`) use presence-only drift checks; immutable files (DLLs, addons, shaders, assets) are verified by SHA256.
6. **Versioned pending-change signature:** `Plan.ApplySignatureWithVersions(versions map[string]string)` sorts provider IDs deterministically so pinned version changes trigger pending-change detection.

## Adding a New Mod Provider

1. **Config (`internal/config`):** Add toggle/override fields to `ModsConfig` and handle clearing in `GameConfig.ClearMods`.
2. **Catalog & Fetch (`internal/catalog`, `internal/fetch`):** Add remote source/release lookup (respecting `SourceMask` and ETag caching) and verified download/extraction into `~/.cache/solas/downloads/`.
3. **Planner (`internal/planner`):** Add provider ID/name constants (`planner.go`), chaining and `WINEDLLOVERRIDES` rules (`mods_chain.go`), mod interaction constraints (`mods.go`), and warnings (`warnings.go`).
4. **Apply Provider (`internal/apply`):** Implement `ModProvider` in `internal/apply/providers_<name>.go` and register it in `NewDefaultRegistry` (`providers_builtin.go`).
5. **UI & CLI (`internal/app`, `internal/ui`, `cmd/solas`):** Wire version preferences (if versioned) and presentation controls via `planner.EvaluateModRules` without duplicating planner logic in `internal/ui`.
6. **Tests:** Add planner matrix tests in `internal/planner/` and transactional apply/drift/restore tests in `internal/apply/`.
