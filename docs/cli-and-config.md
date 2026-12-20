# CLI & Configuration Reference

## Subcommands & Flags

Global persistent flag accepted by all commands (including `solas run` before `--`):
- `--color WHEN`: color output mode (`auto`, `always`, `never`; default `auto`).

Running `solas` with no arguments execs `solas-gui`. Running `solas -v` / `solas --version` or `solas version` prints the version string.

| Command | Group | Purpose | Flags |
| :--- | :--- | :--- | :--- |
| `solas scan` | Game | Scan Steam libraries, inspect binaries, report RenoDX/Luma matches and mod status | `-j/--json`, `--steam-root PATH`, `--config-dir PATH`, `--backup-dir PATH` |
| `solas preview <appid>` | Game | Preview DLL chain, INI edits, `WINEDLLOVERRIDES`, env vars, warnings, and command | `-j/--json`, `--steam-root PATH`, `--config-dir PATH`, `--backup-dir PATH` |
| `solas apply <appid>` | Game | Download artifacts, back up originals, deploy mods/INIs, patch prefix `user.reg` | `-j/--json`, `-f/--force`, `--steam-root PATH`, `--config-dir PATH`, `--backup-dir PATH`, `--cache-dir PATH`, `--shaders-dir PATH` |
| `solas restore <appid>` | Game | Remove deployed mods, restore original backups, revert prefix `user.reg` | `-j/--json`, `--backup-dir PATH` |
| `solas run [--app-id APPID] -- <cmd> [args...]` | Steam | `<2ms` Steam launch wrapper (`syscall.Exec`) | `--app-id APPID`, `--color WHEN` (before `--`) |
| `solas hook <appid>` | Steam | Back up `localconfig.vdf` and set `LaunchOptions` to `solas run -- %command%` (Steam must be stopped) | `-j/--json`, `--steam-root PATH`, `--config-dir PATH`, `--solas-bin PATH` |
| `solas unhook <appid>` | Steam | Remove Solas from `localconfig.vdf` and restore saved custom `LaunchOptions` (Steam must be stopped) | `-j/--json`, `--clear`, `--steam-root PATH`, `--config-dir PATH` |
| `solas shaders list` (`ls`) | Resources | List available and installed shared ReShade shader packs | `-j/--json`, `--installed`, `--refresh`, `--shaders-dir PATH` |
| `solas shaders install <pack>...` (`add`) | Resources | Install one or more shader packs (validates all arguments before mutating) | `-j/--json`, `--refresh`, `--shaders-dir PATH` |
| `solas shaders remove <pack>...` (`rm`, `uninstall`) | Resources | Remove one or more installed shader packs | `-j/--json`, `--shaders-dir PATH` |
| `solas shaders update` (`upgrade`) | Resources | Update all installed shader packs | `-j/--json`, `--refresh` (default `true`), `--shaders-dir PATH` |
| `solas completion <bash\|zsh\|fish>` | Other | Generate shell completion scripts | Standard Cobra completion flags |
| `solas version` | Other | Print resolved Solas version | - |
| `solas help [command]` | Other | Show command help | - |

## Exit Codes

| Code | Meaning |
| :--- | :--- |
| `0` | Success (including `restore` when no mods are applied, or `hook`/`unhook` no-op) |
| `1` | Runtime error (I/O failure, Steam running during hook/unhook, anti-cheat blocked without `--force`, download/extraction failure, game not found) |
| `2` | Usage error (invalid flag, invalid `--color` value, malformed/empty AppID, missing required arguments) |

## JSON Output Contracts (`--json`)

All `--json` commands emit indented JSON to `stdout` and suppress diagnostic warnings from `stdout`. Empty list fields serialize as `[]` rather than `null`.

- **`solas scan --json`**: JSON array of `app.ScannedGame` (`game`, `analysis`, `renodx`, `luma`, `applied`, `drift`, `configured`).
- **`solas preview <appid> --json`**: Object with `app_id`, `game`, `analysis`, `renodx`, `luma`, `configured`, `applied`, `drift`, `config`, `plan`, `command_preview`, `dll_chain_summary`.
- **`solas apply <appid> --json`**: `apply.ApplyResult` (`app_id`, `target_dir`, `summary`, `deployed_files`, `patched_inis`, `removed_files`, `user_reg_path`, `user_reg_updated`, `manifest_path`).
- **`solas restore <appid> --json`**: `apply.RestoreResult` (`app_id`, `target_dir`, `restored`, `removed_files`, `restored_files`, `user_reg_path`, `user_reg_reverted`).
- **`solas hook` / `unhook <appid> --json`**: `steam.HookResult` (`vdf_path`, `backup_path`, `changed`, `previous_options`, `new_options`).
- **`solas shaders list --json`**: `{"shaders_dir": "...", "packs": [...]}`.
- **`solas shaders install` / `remove` / `update --json`**: Array of per-pack install/removal results or `fetch.ShaderUpdateSummary`.

## Environment Variables

### Runtime, CLI & Diagnostics

| Variable | Effect |
| :--- | :--- |
| `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_STATE_HOME` | Override standard XDG base directories (ignored unless absolute paths per XDG spec). |
| `GITHUB_TOKEN` | Optional GitHub API bearer token sent to `api.github.com` during catalog refreshes to raise rate limits. |
| `NO_COLOR` | Non-empty disables ANSI colors when `--color=auto`. |
| `CLICOLOR_FORCE` | Non-empty and non-`"0"` forces ANSI colors when `--color=auto`. |
| `SOLAS_DEBUG` | Set to `1` to enable debug-level structured logs in `~/.local/state/solas/solas.log`. |
| `SOLAS_SMOKE_EXIT` | Set to `1` to launch `solas-gui` with synthetic fixtures and exit immediately on first idle (no user file access). |
| `SOLAS_SCREENSHOT_DIR` | Directory path for `solas-gui` headless-fixture screenshot capture mode (renders all 17 UI screens and exits). |
| `STEAM_COMPAT_APP_ID`, `SteamAppId`, `SteamGameId` | Checked in order by `solas run` to detect the active Steam AppID when `--app-id` is not passed. |

### Artifact Source Overrides

Each mod family supports optional `*_PATH` (local file), `*_URL` (HTTPS URL), and `*_SHA256` (expected hex digest) overrides in `internal/fetch`:

- `SOLAS_RESHADE_{PATH,URL,SHA256}` and `SOLAS_RESHADE_ADDON_{PATH,URL,SHA256}`
- `SOLAS_OPTISCALER_{PATH,URL,SHA256}`
- `SOLAS_SPECIALK_{PATH,URL,SHA256}`
- `SOLAS_RENODX_{PATH,URL,SHA256}`
- `SOLAS_LUMA_{PATH,URL,SHA256}`
- `SOLAS_D3DCOMPILER_47_X64_{PATH,URL,SHA256}` and `SOLAS_D3DCOMPILER_47_X86_{PATH,URL,SHA256}`

## Configuration Files (`~/.config/solas/`)

### Global Preferences (`config.json`)

```json
{
  "reshade_version": "",
  "optiscaler_version": "",
  "specialk_version": "",
  "hide_window_controls": false
}
```

Empty version strings resolve the latest upstream release (falling back to cached versions when offline).

### Per-Game Config (`games/<appid>.json`)

```json
{
  "app_id": "1091500",
  "target_exe": "bin/x64/Cyberpunk2077.exe",
  "tweaks": {
    "hdr_mode": "wayland",
    "ntsync": true,
    "gamescope.width": 3840
  },
  "mods": {
    "reshade": "addon",
    "renodx": true,
    "luma": false,
    "optiscaler": true,
    "specialk": false,
    "alt_proxy_fallback": false,
    "dlss_spoofing": false,
    "proxy_dll": "dxgi.dll",
    "proxy_dll_auto": true,
    "renodx_addon": "renodx-cp2077.addon64",
    "luma_mod": ""
  },
  "extra_env": {
    "DXVK_HUD": "fps"
  },
  "extra_args": [
    "--launcher-skip"
  ]
}
```

- `target_exe`: Optional relative path override for multi-executable games.
- `mods.reshade`: `""` (off), `"standard"`, or `"addon"`.
- `mods.proxy_dll` / `mods.proxy_dll_auto`: Persisted at configure/apply time so `solas run` can emit `WINEDLLOVERRIDES` without scanning the game directory at launch time.
- Legacy v0.1/v0.2 top-level tweak keys (`hdr_mode`, `wayland_driver`, `gamescope`, `mangohud`, `gamemode`, `lsfg_vk`, `ntsync`, `fsr4_upgrade`) are migrated into `tweaks` on decode.

### Steam Hook Backups (`steam_hooks.json`)

Stores the original `LaunchOptions` string per Steam root / AppID before `solas hook` modifies `localconfig.vdf`, enabling symmetric restoration on `solas unhook`.

## Tweaks Registry Schema (`internal/tweaks/tweaks.json`)

Runtime tweaks and wrappers are defined declaratively in `internal/tweaks/tweaks.json` (embedded via `//go:embed`) and validated on load (including acyclic `implies` checks).

Top-level object:
- `version` (int): schema version (`1`).
- `groups` (`[]GroupDef`): UI/grouping sections (`id`, `title`, optional `preset: true`).
- `tweaks` (`[]TweakDef`): tweak definitions.

`TweakDef` fields:
- `id`, `group`, `title`, `imply_label`, `subtitle`, `preferred_gpu_subtitle`: identity and UI copy.
- `kind`: `"bool"`, `"enum"`, `"int"`, `"string"`, or `"expander"` (container with `children`).
- `default`, `min`, `max`, `step`, `page_step`, `omit_if_zero`: value constraints.
- `options` (`[]EnumOption` for `kind: "enum"`): `value`, `label`, `imply_label`, `subtitle`, `requires`, `env`, `env_merge`, `game_args`, `implies`.
- `requires` (`HostRequirement`): optional host capability probe (`session`, `binary`, `any_binary`, `vulkan_layers`, `library`, `label`).
- `preferred_gpu`, `api_hint`: optional GPU preference subtitle and non-matching graphics API notice (`preferred_apis`, `code`, `severity`, `message`).
- `env` (`map[string]string`) & `env_merge` (`""` replace, `"comma"`, or `"semi"`): environment variable emission.
- `wrapper` (`WrapperDef`): launch command wrapper (`binary`, `priority` ascending order, optional `fixed_args`, optional `separator` such as `"--"`).
- `arg` (`[]string` on expander children): wrapper argument template supporting `{value}` expansion.
- `game_args` (`[]string`): extra arguments appended to the game command.
- `implies` (`map[string]any`): implied target tweak values (validated acyclic).
- `conflicts` (`[]ConflictRule`): warning rules emitted when two tweaks are both active (`with`, `code`, `severity`, `message`).
