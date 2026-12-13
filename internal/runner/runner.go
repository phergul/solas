package runner

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

// ErrUsage indicates invalid or incomplete arguments passed to `solas run`.
var ErrUsage = errors.New("usage: solas run [--app-id <id>] -- <command> [args...]")

// Run resolves the current Steam game's Solas config, merges environment and wrappers,
// and replaces the current process via syscall.Exec.
func Run(args []string) error {
	store, err := config.DefaultStore()
	if err != nil {
		// Fall back to direct pass-through if XDG config cannot be resolved.
		store = nil
	}

	argv, env, err := Prepare(args, os.Environ(), store)
	if err != nil {
		return err
	}

	binPath, err := exec.LookPath(argv[0])
	if err != nil {
		return fmt.Errorf("resolve executable %q: %w", argv[0], err)
	}

	if err := syscall.Exec(binPath, argv, env); err != nil {
		return fmt.Errorf("exec %q: %w", binPath, err)
	}
	return nil
}

// Prepare computes the final argv and environment for `solas run` without executing.
// When no AppID is present or no saved Solas config exists, it passes through unchanged.
func Prepare(args []string, environ []string, store *config.Store) (argv []string, env []string, err error) {
	cmdArgs, overrideAppID, err := ParseRunArgs(args)
	if err != nil {
		return nil, nil, err
	}

	appID := strings.TrimSpace(overrideAppID)
	if appID == "" {
		appID = ResolveAppID(environ)
	}
	if appID == "" || store == nil {
		return cmdArgs, cloneEnv(environ), nil
	}

	cfg, exists, err := store.Load(appID)
	if err != nil {
		return nil, nil, err
	}
	if !exists || cfg.IsDefault() {
		return cmdArgs, cloneEnv(environ), nil
	}

	// Avoid scanning the game directory at launch time to keep overhead <2ms.
	// Non-DXGI games (DX9/OpenGL) rely on cfg.Mods.ProxyDLL persisted at configure/apply time.
	plan := planner.Build(cfg, inspect.Analysis{})
	return plan.EffectiveCommand(cmdArgs), MergeEnv(environ, plan.Env), nil
}

// ParseRunArgs parses `solas run [--app-id <id>] -- <command> [args...]`.
func ParseRunArgs(args []string) (cmdArgs []string, appIDOverride string, err error) {
	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == "--" {
			i++
			break
		}
		if tok == "--app-id" {
			if i+1 >= len(args) {
				return nil, "", errors.New("--app-id requires a value")
			}
			appIDOverride = args[i+1]
			i += 2
			continue
		}
		if after, ok := strings.CutPrefix(tok, "--app-id="); ok {
			appIDOverride = after
			i++
			continue
		}
		// No leading "--" separator: treat remaining args as the target command.
		break
	}

	cmdArgs = args[i:]
	if len(cmdArgs) == 0 {
		return nil, "", ErrUsage
	}
	return slices.Clone(cmdArgs), appIDOverride, nil
}

// ResolveAppID resolves the Steam AppID from environ in priority order:
// STEAM_COMPAT_APP_ID -> SteamAppId -> SteamGameId.
func ResolveAppID(environ []string) string {
	var compatID, appID, gameID string
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case "STEAM_COMPAT_APP_ID":
			compatID = strings.TrimSpace(v)
		case "SteamAppId":
			appID = strings.TrimSpace(v)
		case "SteamGameId":
			gameID = strings.TrimSpace(v)
		}
	}

	for _, v := range [3]string{compatID, appID, gameID} {
		if v != "" && v != "0" {
			return v
		}
	}
	return ""
}

// MergeEnv merges planEnv into baseEnv without mutating baseEnv.
// Existing WINEDLLOVERRIDES entries are preserved by semicolon-appending plan overrides.
func MergeEnv(baseEnv []string, planEnv map[string]string) []string {
	out := cloneEnv(baseEnv)
	if len(planEnv) == 0 {
		return out
	}

	idxByKey := make(map[string]int, len(planEnv))
	for i, entry := range out {
		if k, _, ok := strings.Cut(entry, "="); ok {
			if _, wanted := planEnv[k]; wanted {
				idxByKey[k] = i
			}
		}
	}

	for _, k := range slices.Sorted(maps.Keys(planEnv)) {
		val := planEnv[k]
		if existingIdx, ok := idxByKey[k]; ok {
			if k == "WINEDLLOVERRIDES" {
				_, existingVal, _ := strings.Cut(out[existingIdx], "=")
				val = planner.MergeWineDLLOverrides(existingVal, val)
			}
			out[existingIdx] = k + "=" + val
		} else {
			idxByKey[k] = len(out)
			out = append(out, k+"="+val)
		}
	}

	return out
}

func cloneEnv(env []string) []string {
	return slices.Clone(env)
}
