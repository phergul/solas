package runner

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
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

	binPath, err := lookPathInEnv(argv[0], env)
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
		if overrideAppID != "" && errors.Is(err, config.ErrInvalidAppID) {
			return nil, nil, err
		}
		fmt.Fprintf(os.Stderr, "solas: warning: failed to load config for app %q (%v); launching game without overrides\n", appID, err)
		return cmdArgs, cloneEnv(environ), nil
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
			if i+1 >= len(args) || args[i+1] == "--" || strings.TrimSpace(args[i+1]) == "" {
				return nil, "", fmt.Errorf("%w: --app-id requires a value", ErrUsage)
			}
			appIDOverride = args[i+1]
			i += 2
			continue
		}
		if after, ok := strings.CutPrefix(tok, "--app-id="); ok {
			if strings.TrimSpace(after) == "" {
				return nil, "", fmt.Errorf("%w: --app-id requires a value", ErrUsage)
			}
			appIDOverride = after
			i++
			continue
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			return nil, "", fmt.Errorf("%w: unknown flag %q", ErrUsage, tok)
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
// Existing WINEDLLOVERRIDES entries are preserved by semicolon-appending plan overrides,
// and duplicate keys in baseEnv that are overridden by planEnv are collapsed cleanly.
func MergeEnv(baseEnv []string, planEnv map[string]string) []string {
	if len(planEnv) == 0 {
		return cloneEnv(baseEnv)
	}

	// Collect any existing WINEDLLOVERRIDES values from baseEnv (combining duplicates in order).
	var existingWineOV string
	if _, hasOV := planEnv["WINEDLLOVERRIDES"]; hasOV {
		for _, entry := range baseEnv {
			if k, v, ok := strings.Cut(entry, "="); ok && k == "WINEDLLOVERRIDES" {
				existingWineOV = planner.MergeWineDLLOverrides(existingWineOV, v)
			}
		}
	}

	resolved := make(map[string]string, len(planEnv))
	for k, v := range planEnv {
		if k == "WINEDLLOVERRIDES" && existingWineOV != "" {
			v = planner.MergeWineDLLOverrides(existingWineOV, v)
		}
		resolved[k] = v
	}

	out := make([]string, 0, len(baseEnv)+len(planEnv))
	emitted := make(map[string]bool, len(planEnv))
	for _, entry := range baseEnv {
		if k, _, ok := strings.Cut(entry, "="); ok {
			if newVal, wanted := resolved[k]; wanted {
				if emitted[k] {
					continue
				}
				out = append(out, k+"="+newVal)
				emitted[k] = true
				continue
			}
		}
		out = append(out, entry)
	}

	for _, k := range slices.Sorted(maps.Keys(resolved)) {
		if !emitted[k] {
			out = append(out, k+"="+resolved[k])
		}
	}

	return out
}

func lookPathInEnv(file string, env []string) (string, error) {
	if strings.ContainsRune(file, '/') {
		if err := checkExecutable(file); err != nil {
			return "", &exec.Error{Name: file, Err: err}
		}
		return file, nil
	}
	var pathEnv string
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "PATH" {
			pathEnv = v
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			dir = "."
		}
		cand := filepath.Join(dir, file)
		if checkExecutable(cand) == nil {
			return cand, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

func checkExecutable(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return syscall.EISDIR
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return os.ErrPermission
	}
	return nil
}

func cloneEnv(env []string) []string {
	return slices.Clone(env)
}
