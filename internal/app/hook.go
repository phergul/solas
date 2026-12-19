package app

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/steam"
)

// ResolveSolasBin returns "solas" if available in PATH, or an executable sibling/prefix path.
func ResolveSolasBin() string {
	if _, err := exec.LookPath("solas"); err == nil {
		return "solas"
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "solas"
	}
	var bases []string
	bases = append(bases, exe)
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" && resolved != exe {
		bases = append(bases, resolved)
	}
	for _, base := range bases {
		dir := filepath.Dir(base)
		for _, cand := range []string{
			filepath.Join(dir, "solas"),
			filepath.Join(dir, "..", "bin", "solas"),
			filepath.Join(dir, "..", "..", "bin", "solas"),
		} {
			clean := filepath.Clean(cand)
			if fi, sErr := os.Stat(clean); sErr == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 {
				return clean
			}
		}
	}
	return "solas"
}

// ResolveGameLocalConfig finds the active localconfig.vdf path for a scanned Steam game.
func ResolveGameLocalConfig(game steam.Game) (string, error) {
	vdfPath := strings.TrimSpace(game.LocalConfigPath)
	if vdfPath == "" && strings.TrimSpace(game.SteamRoot) != "" {
		paths, err := steam.FindLocalConfigPaths(game.SteamRoot)
		if err != nil {
			return "", err
		}
		if len(paths) > 0 {
			vdfPath = paths[0]
		}
	}
	if vdfPath == "" {
		return "", errors.New("no Steam localconfig.vdf found for this installation")
	}
	return vdfPath, nil
}

// HookLocalConfigForGame hooks game's Steam LaunchOptions and persists any replaced custom options
// in store so UnhookLocalConfigForGame can restore them later.
func HookLocalConfigForGame(store *config.Store, game steam.Game, solasBin string) (steam.HookResult, error) {
	vdfPath, err := ResolveGameLocalConfig(game)
	if err != nil {
		return steam.HookResult{}, err
	}
	if strings.TrimSpace(solasBin) == "" {
		solasBin = ResolveSolasBin()
	}
	res, err := steam.HookLocalConfig(vdfPath, game.AppID, solasBin)
	if err != nil {
		return steam.HookResult{}, err
	}
	if store != nil && res.Changed {
		prev := strings.TrimSpace(res.PreviousOptions)
		if prev != "" && !steam.IsHooked(prev) {
			if saveErr := store.SaveHookBackup(game.AppID, prev); saveErr != nil {
				slog.Warn("failed to persist previous Steam launch options", "app_id", game.AppID, "err", saveErr)
			}
		} else if prev == "" {
			if delErr := store.DeleteHookBackup(game.AppID); delErr != nil {
				slog.Warn("failed to clear stale Steam launch option backup", "app_id", game.AppID, "err", delErr)
			}
		}
	}
	return res, nil
}

// UnhookLocalConfigForGame removes Solas from game's Steam LaunchOptions, restoring previously
// saved custom options from store unless clearSaved is true.
func UnhookLocalConfigForGame(store *config.Store, game steam.Game, clearSaved bool) (steam.HookResult, error) {
	vdfPath, err := ResolveGameLocalConfig(game)
	if err != nil {
		return steam.HookResult{}, err
	}
	restoreOpts := ""
	if store != nil && !clearSaved {
		if saved, ok, loadErr := store.LoadHookBackup(game.AppID); loadErr == nil && ok {
			restoreOpts = saved
		} else if loadErr != nil {
			slog.Warn("failed to read previous Steam launch options backup", "app_id", game.AppID, "err", loadErr)
		}
	}
	res, err := steam.UnhookLocalConfig(vdfPath, game.AppID, restoreOpts)
	if err != nil {
		return steam.HookResult{}, err
	}
	if store != nil && res.Changed {
		if delErr := store.DeleteHookBackup(game.AppID); delErr != nil {
			slog.Warn("failed to delete consumed Steam launch option backup", "app_id", game.AppID, "err", delErr)
		}
	}
	return res, nil
}

// FindGameByAppID locates an installed Steam game by AppID without running binary inspection.
func FindGameByAppID(steamRoot, appID string) (steam.Game, error) {
	games, err := ScanGames(steamRoot)
	if err != nil {
		return steam.Game{}, err
	}
	for i := range games {
		if games[i].AppID == appID {
			return games[i], nil
		}
	}
	return steam.Game{}, fmt.Errorf("app %s %w", appID, ErrGameNotFound)
}
