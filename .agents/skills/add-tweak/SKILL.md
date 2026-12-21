---
name: add-tweak
description: >-
  Research and add one or more Linux gaming, Proton, DXVK, VKD3D-Proton, Mesa,
  or launch-wrapper tweaks to Solas's declarative tweak registry
  (internal/tweaks/tweaks.json). Use when the user asks to add a tweak,
  environment variable (for example PROTON_USE_SDL=1), or wrapper option to Solas.
---

# Add Tweak to Solas Registry

Add one or more runtime tweaks to `internal/tweaks/tweaks.json` with accurate,
up-to-date upstream metadata and full schema validation.

## Steps

### 1. Inspect the Existing Registry and Schema

Read these files first to avoid duplicates and match existing conventions:
- `internal/tweaks/tweaks.json`
- `internal/tweaks/schema.go`
- `internal/tweaks/validate.go`

Check existing `groups`, tweak `id`s, emitted `env` keys, and `wrapper` binaries
so you can spot duplicates and wire up any relevant `implies` or `conflicts`.

### 2. Research Up-to-Date Upstream Information

Search for each requested tweak (run independent searches in parallel when
adding multiple tweaks). Follow this tiered source priority:

1. **Upstream repos and official docs (source of truth):**
   - ValveSoftware/Proton (`README.md`, `proton` script, release notes)
   - GloriousEggroll/proton-ge-custom and CachyOS/proton-cachyos
   - doitsujin/dxvk and HansKristian-Work/vkd3d-proton
   - ValveSoftware/gamescope and Mesa (`docs.mesa3d.org/envvars.html`)
2. **Curated Linux gaming distro wikis:**
   - CachyOS Wiki (Gaming section)
   - Arch Wiki (Gaming, Steam, Wine, Wayland)
   - Bazzite and Nobara documentation
   - PCGamingWiki
3. **Open web search fallback:**
   - GitHub commits, PRs, issues, Phoronix, GamingOnLinux, and project wikis
     for newly added flags not yet documented in READMEs or distro wikis.

Verify for each tweak:
- Exact environment variable name(s), wrapper binary/args, or game args, and
  all valid values (`bool`, `enum`, `int`, `string`, or `expander`).
- Current status: active, experimental, deprecated, or already default-on. If a
  tweak is deprecated or a no-op in current runtimes, pause and confirm with
  the user before adding it.
- Runtime scope: upstream Proton vs fork-specific (Proton-GE, Proton-CachyOS,
  Proton-EM, etc.). Fork-specific tweaks are allowed; keep `subtitle` clean and
  fork-free (report fork-specific details in the final summary instead).
- Host prerequisites (`requires`), GPU vendor affinity (`preferred_gpu`),
  graphics API relevance (`api_hint`), list-merge semantics (`env_merge`), and
  interactions (`implies`, `conflicts`) with existing tweaks in `tweaks.json`.

### 3. Map to `TweakDef` and Edit `internal/tweaks/tweaks.json`

Follow the exact schema contracts from `internal/tweaks/schema.go`,
`internal/host/host.go`, and `internal/inspect/types.go`:

- **`id`**: lowercase `snake_case` (use `<parent>.<child>` for `expander`
  children).
- **`group`**: place under the best existing group (`presets`, `display`,
  `upscaling`, `runtime`). Only add a new group if none fit; if you do, update
  the group-count check in `internal/tweaks/registry_test.go`.
- **`title` and `subtitle`**: concise Adwaita row copy using plain ASCII
  punctuation (no em-dashes or middle-dots).
- **`kind`**:
  - `"bool"` for standard on/off flags (e.g. `PROTON_USE_SDL=1`).
  - `"enum"` when a variable takes distinct modes (include an `"off"` default
    option with no `env`).
  - `"int"` with `min`, `max`, `step`, `page_step`, and `omit_if_zero` (when
    `0` means auto/unset) for numeric settings.
  - `"string"` for freeform values.
  - `"expander"` for launch wrappers or composite options with `children`.
- **`requires`**:
  - `session`: `"Wayland"` or `"X11"`.
  - Tool probes: `binary`, `any_binary`, `vulkan_layers`, `library`, plus
    `label` when a friendly name is clearer than the filename.
- **`preferred_gpu`**: `"AMD"`, `"NVIDIA"`, or `"Intel"` (optionally add a
  shorter `preferred_gpu_subtitle` for the mismatch suffix).
- **`api_hint`**: `preferred_apis` must use values from `"DX12"`, `"DX11"`,
  `"DX10"`, `"DX9"`, `"Vulkan"`, `"OpenGL"`; `severity` in `"info"`,
  `"warning"`, `"danger"`.
- **`env_merge`**: omit for replace; use `"comma"` or `"semi"` for delimited
  list variables (such as `VKD3D_CONFIG` or `DXVK_HUD`) so multiple tweaks do
  not clobber each other.
- **`wrapper`**: set `priority` in ascending outermost-to-innermost order
  (`gamescope` = 10, `gamemode` = 20, `mangohud` = 30) and `separator` (e.g.
  `"--"`) when required.
- **`implies` and `conflicts`**: reference only existing tweak IDs; `implies`
  must stay acyclic; `conflicts[].severity` in `"info"`, `"warning"`,
  `"danger"`.

Keep `internal/tweaks/tweaks.json` as the single source of truth; do not
duplicate tweak entries into `docs/`. Add a targeted test in
`internal/planner/planner_test.go` only when the new tweak uses non-trivial
planning rules (`implies`, `conflicts`, `env_merge`, `api_hint`, or a new
`wrapper`).

### 4. Verify

Run the full verification suite and confirm zero failures and zero GTK/CSS
warnings:

```bash
make build
make test
make lint
make validate
SOLAS_SMOKE_EXIT=1 ./bin/solas
```

### 5. Report Back

Summarize each added tweak (ID, group, kind, emitted env/wrapper/args, and any
`requires`, `conflicts`, `implies`, or `api_hint`), cite the sources checked,
and note any fork-specific or experimental caveats.
