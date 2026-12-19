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

Artwork filenames (check both `<appid>/<file>` and `<appid>/*/<file>`):
- Capsule: `library_600x900.{jpg,png}`, `library_capsule.jpg`, `library_header.jpg`, `header.jpg`
- Hero: `library_hero.{jpg,png}`
- Logo: `logo.{png,jpg}`

## Steam Hooking Contracts

| Mechanism | Scope | Live without Steam restart? | Notes |
| :--- | :--- | :--- | :--- |
| Prefix `user.reg` (`[Software\\Wine\\DllOverrides]`) | DLL overrides only | Yes | Proton reads `user.reg` on every launch. |
| `localconfig.vdf` (`solas run -- %command%`) | Env vars, wrappers, args | Yes after 1-time hook | Steam caches `localconfig.vdf` in RAM; stop Steam before editing. |
| `compatibilitytools.d` global wrapper | All Proton games + Proton selection | Yes after 1-time register | Run `gamescope` on host outside Steam Linux Runtime Sniper (AppID `1628350`). |

Do not use Steam CEF remote debugging (`127.0.0.1:8080`).

## DLL Chaining Matrix

Primary proxy defaults to `dxgi.dll` (`d3d9.dll` for DX9, `opengl32.dll` for OpenGL).

| Enabled Mods | Primary Proxy | Chained Files | INI Edits | Wine DLL Overrides |
| :--- | :--- | :--- | :--- | :--- |
| ReShade | `dxgi.dll` | `d3dcompiler_47.dll` | `ReShade.ini` shader paths | `dxgi=n,b;d3dcompiler_47=n` |
| RenoDX | `dxgi.dll` (ReShade Addon) | `d3dcompiler_47.dll`, `renodx-*.addon64` | `ReShade.ini` addons enabled | `dxgi=n,b;d3dcompiler_47=n` |
| OptiScaler | `dxgi.dll` (or `winmm.dll`) | - | `OptiScaler.ini` backend | `dxgi=n,b` (or `winmm=n,b`) |
| OptiScaler + ReShade / RenoDX | `dxgi.dll` (OptiScaler) | `ReShade64.dll` (Addon), `d3dcompiler_47.dll`, optional `renodx-*.addon64` | `OptiScaler.ini`: `LoadReshade=true` | `dxgi=n,b;d3dcompiler_47=n` |
| Alt proxy fallback + ReShade / RenoDX | `dxgi.dll` (ReShade Addon) | `winmm.dll` (OptiScaler), `d3dcompiler_47.dll`, optional `renodx-*.addon64` | `OptiScaler.ini` backend | `dxgi=n,b;winmm=n,b;d3dcompiler_47=n` |

## Upstream Artifact Rules

- **ReShade:** `ReShade_Setup_<ver>_Addon.exe` is a self-extracting ZIP. Extract `ReShade64.dll` / `ReShade32.dll` directly with stdlib `archive/zip` (no Wine).
- **`d3dcompiler_47.dll`:** Required for HLSL shader compilation under Proton; cache verified x64/x86 copies and place alongside ReShade with `d3dcompiler_47=n`.
- **OptiScaler:** `.7z` archive extracted via `github.com/bodgit/sevenzip`.
- **RenoDX:** Mod index at `https://raw.githubusercontent.com/wiki/clshortfuse/renodx/Mods.md`; snapshot builds at `https://api.github.com/repos/clshortfuse/renodx/releases/tags/snapshot`.

## Linux HDR & Runtime Environment Matrix

| Feature | Env Vars | Command Wrapper |
| :--- | :--- | :--- |
| HDR (Wayland Native) | `PROTON_ENABLE_WAYLAND=1 PROTON_ENABLE_HDR=1 DXVK_HDR=1` | - |
| HDR (Gamescope) | `DXVK_HDR=1` | `gamescope -W <w> -H <h> -r <hz> -f --hdr-enabled [--adaptive-sync] --` |
| Native Wayland Driver | `PROTON_ENABLE_WAYLAND=1` | - |
| Proton NTSync | `PROTON_USE_NTSYNC=1` | - |
| FSR 4 Upgrade (FSR 3.1+ DX12 games) | `PROTON_FSR4_UPGRADE=1` | - |
| Lossless Scaling (`lsfg-vk`) | `ENABLE_LSFG=1` | - |
| GameMode | - | `gamemoderun` |
| MangoHud | - | `mangohud` |

Launch wrapper resolves AppID from `STEAM_COMPAT_APP_ID`, `SteamAppId`, or `SteamGameId`, merges `WINEDLLOVERRIDES` by `;`-appending instead of clobbering, and executes via `syscall.Exec`.
