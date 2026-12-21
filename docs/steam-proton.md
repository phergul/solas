# Steam & Proton Technical Reference

## Steam Linux Paths

| Path | Native Steam | Flatpak Steam | Snap Steam |
| :--- | :--- | :--- | :--- |
| Root | `~/.local/share/Steam` (or `~/.steam/steam`) | `~/.var/app/com.valvesoftware.Steam/.local/share/Steam` | `~/snap/steam/common/.local/share/Steam` |
| Libraries | `<root>/steamapps/libraryfolders.vdf` | Same under Flatpak root | Same under Snap root |
| App manifests | `<library>/steamapps/appmanifest_<appid>.acf` | Same | Same |
| Wine prefix | `<library>/steamapps/compatdata/<appid>/pfx` | Same | Same |
| Launch options | `<root>/userdata/<steam3id>/config/localconfig.vdf` | Same | Same |
| Artwork | `<root>/appcache/librarycache/<appid>/` (flat or hashed subdirs) | Same | Same |
| Custom compat tools | `<root>/compatibilitytools.d/` | Same | Same |

Artwork filenames (checked under both `<appid>/<file>` and `<appid>/*/<file>`):
- Capsule: `library_600x900.{jpg,png}`, `library_capsule.jpg`, `library_header.jpg`, `header.jpg`
- Hero: `library_hero.{jpg,png}`
- Logo: `logo.{png,jpg}`

## Steam Hooking Contracts

| Mechanism | Scope | Live without Steam restart? | Notes |
| :--- | :--- | :--- | :--- |
| Prefix `user.reg` (`[Software\\Wine\\DllOverrides]`) | DLL overrides only | Yes | Proton reads `user.reg` on every launch. |
| `localconfig.vdf` (`solas run -- %command%`) | Env vars, wrappers, args | Yes after 1-time hook | Steam caches `localconfig.vdf` in RAM; stop Steam before editing. Always backed up before patching. |

Do not use Steam CEF remote debugging (`127.0.0.1:8080`).

## DLL Chaining Matrix

See [Mod Providers & Chaining](mod-providers.md#5-mod-chaining-and-conflict-matrix) for the canonical 5-mod chaining matrix covering ReShade, RenoDX, Luma Framework, OptiScaler, and Special K.

## Upstream Artifact Rules

- **ReShade:** Tags from `https://api.github.com/repos/crosire/reshade/tags?per_page=30`; installers (`ReShade_Setup_<ver>[_Addon].exe`) from `https://reshade.me/downloads/` are self-extracting ZIP archives. `ReShade64.dll` / `ReShade32.dll` are extracted directly with stdlib `archive/zip` (no Wine).
- **ReShade Shader Packs:** Pack list from `https://raw.githubusercontent.com/crosire/reshade-shaders/list/EffectPackages.ini`; archives are extracted into `~/.local/share/solas/shaders/` and tracked in `installed.json`.
- **`d3dcompiler_47.dll`:** Required for HLSL shader compilation under Proton; cached and verified for target architecture (x64 and x86 defaults from Mozilla `fxc2` Windows 10 SDK `10.0.17134.12` with pinned SHA256; overridable via env vars) and placed alongside ReShade with `d3dcompiler_47=n`.
- **OptiScaler:** Releases from `https://api.github.com/repos/optiscaler/OptiScaler/releases?per_page=30`; `.7z` archives extracted via `github.com/bodgit/sevenzip`.
- **Special K:** Releases from `https://api.github.com/repos/SpecialKO/SpecialK/releases?per_page=30`; `.7z` archives extracted via `github.com/bodgit/sevenzip` (`SpecialK64.dll` / `SpecialK32.dll`).
- **RenoDX:** Mod index at `https://raw.githubusercontent.com/wiki/clshortfuse/renodx/Mods.md`; snapshot builds at `https://api.github.com/repos/clshortfuse/renodx/releases/tags/snapshot`.
- **Luma Framework:** Per-game `.zip` releases from `https://api.github.com/repos/Filoppi/Luma-Framework/releases?per_page=30`; extracted via stdlib `archive/zip`, preserving allowlisted root-level upscaler companion DLLs (`amd_fidelityfx_*`, `libxess*`, `libxell.dll`, `nvngx_dlss*`) and Luma-scoped HLSL compiler DLLs (`Luma/d3dcompiler_47.dll`, `Luma/dxcompiler.dll`, `Luma/dxil.dll`) verified for target architecture while stripping bundled root proxy/ReShade binaries (`dxgi.dll`, `ReShade64.dll`/`ReShade32.dll`, `ReShade.ini`, root `d3dcompiler_47.dll`) and license/documentation directories so Solas's `reshade-addon` provider owns ReShade and `ReShade.ini`.
- **Proton Prefix VC++ Runtime Check:** `internal/inspect.InspectPrefixVCRuntime` reads the PE `VS_FIXEDFILEINFO` version of `<pfx>/drive_c/windows/{system32,syswow64}/msvcp140.dll` and `internal/planner` warns when `< 14.40` while Luma or RenoDX is enabled (MSVC 17.10+ addons require `vcrun2022`).

## Linux HDR & Runtime Environment Matrix

| Feature | Env Vars | Command Wrapper |
| :--- | :--- | :--- |
| HDR (Wayland Native) | `PROTON_ENABLE_WAYLAND=1 PROTON_ENABLE_HDR=1 DXVK_HDR=1` | - |
| HDR (Gamescope) | `DXVK_HDR=1` | `gamescope -W <w> -H <h> -r <hz> -f --hdr-enabled [--adaptive-sync] --` |
| Native Wayland Driver | `PROTON_ENABLE_WAYLAND=1` | - |
| Proton NTSync | `PROTON_USE_NTSYNC=1` | - |
| FSR 4 Upgrade (FSR 3.1+ DX12 games) | `PROTON_FSR4_UPGRADE=1` | - |
| Lossless Scaling (`lsfg-vk`) | `ENABLE_LSFG=1` | - |
| OptiScaler DLSS Spoofing | `PROTON_ENABLE_NVAPI=1 PROTON_FORCE_NVAPI=1` | - |
| GameMode | - | `gamemoderun` |
| MangoHud | - | `mangohud` |

Launch wrapper (`solas run`) resolves AppID from `--app-id`, `STEAM_COMPAT_APP_ID`, `SteamAppId`, or `SteamGameId`, merges `WINEDLLOVERRIDES` by `;`-appending instead of clobbering, and executes via `syscall.Exec`.
