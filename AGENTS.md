# AGENTS.md

## Stack & Constraints

- Pure Go (`CGO_ENABLED=0`): headless `solas` CLI + `<2ms` Steam launch wrapper (`cmd/solas`) and `solas-gui` GTK4/Libadwaita binary (`cmd/solas-gui`, installed to `libexec/`).
- UI toolkit: GTK4 + Libadwaita via `codeberg.org/puregotk/puregotk` and Blueprint (`.blp`).
- App ID: `io.github.phergul.Solas`.
- State: plain XDG JSON files (`~/.config/solas/`). No SQLite, no ORM, no background daemon, no webview.
- Prefer Go stdlib. Approved third-party deps are listed in `docs/architecture.md`.

## Go Style (Go 1.27+)

- Use modern Go stdlib idioms:
  - `slices.Sorted(maps.Keys(m))` / `slices.Collect(maps.Keys(m))` instead of manual `make` + `range` + `append` + `sort.Strings`.
  - `slices` (`Sort`, `SortFunc`, `Contains`, `DeleteFunc`, `Compact`) and `maps` (`Keys`, `Values`, `Clone`, `Copy`, `Equal`) instead of `sort.*` and manual loops.
  - `any`, `min`/`max`, `clear`, `for i := range n`, `strings.Cut`/`CutPrefix`/`SplitSeq`, `errors.AsType[T]`, `wg.Go`, `t.Context()`, `new(expr)`, and `omitzero`.
- Run `go fix ./...` if `make lint` reports modernizer diffs.

## Package Boundaries

- `internal/ui` is presentation only. Zero domain logic, zero file/prefix/Steam mutations directly in UI handlers.
- Core packages under `internal/` (outside `internal/ui`) must never import `puregotk` and must pass `go test ./...` headless.
- `internal/planner` is pure: no filesystem, network, or env mutation. GUI preview, `internal/apply`, and `internal/runner` consume the same `Plan`.
- Split `internal/ui` by area (`app.go`, `sidebar.go`, `detail.go`) rather than one monolithic file.
- Keep files focused (~150–400 lines); split same-package files by concern when a file mixes unrelated jobs, without creating extra sub-packages.

## puregotk & Blueprint Rules

- Define window and widget layouts in `internal/ui/blueprint/*.blp`, compile with `blueprint-compiler`, and embed via `//go:embed`.
- Keep references to all GTK signal callback closures on the app/window struct so Go's GC cannot collect active handlers.
- Verify `puregotk` signatures with `go doc codeberg.org/puregotk/puregotk/v4/<pkg>.<Symbol>` instead of guessing.
- In GTK4, `overflow: hidden` is a widget property in `.blp`, not a CSS property.

## Safety Invariants

- Never modify or place files in a game directory without recording an atomic backup manifest first.
- Never write `localconfig.vdf` while Steam is running. Always back up `localconfig.vdf` before patching.
- Never use map-based round-trip serializers for `localconfig.vdf`, `.ini`, or Wine `user.reg`; edit surgically to preserve comments, formatting, and headers.
- Detect anti-cheat (`EasyAntiCheat`, `BattlEye`) and warn before enabling DLL injection.

## Testing

- Test risky invariants and real file formats only: transactional apply/restore (`t.TempDir()`), surgical `localconfig.vdf` / `user.reg` / `.ini` preservation & idempotency, `internal/planner` DLL/env matrix, and archive/VDF/catalog parsers with small fixtures.
- Do not write unit tests for `internal/ui`, `internal/host`, stdlib behavior, or mock interfaces invented only for tests.
- Validate UI via the smoke check (`SOLAS_SMOKE_EXIT=1 ./bin/solas`), not widget mocks.

## Documentation

- Docs must be objective and current-state only: contracts, paths, invariants, tables, and commands.
- Never include conversation history, rationale narratives, "previously we did X", or speculation.
- Do not create new markdown files unless explicitly asked; update existing docs in place.

## Verification

Run after changes:

```bash
make build
make test
make lint
SOLAS_SMOKE_EXIT=1 ./bin/solas
```

All four must exit `0` with zero GTK/CSS warnings.
