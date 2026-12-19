package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
	"github.com/phergul/solas/internal/ui"
)

func buildUIActions(logPath string) ui.Actions {
	return ui.Actions{
		Scan:                 scanLibraryForUI,
		LoadConfig:           config.Load,
		SaveConfig:           config.Save,
		ResetConfig:          config.Delete,
		PlayGame:             launchSteamGame,
		HookCommand:          func() string { return steam.HookCommand(resolveSolasBin()) },
		AutoHook:             autoHookGame,
		ModStatus:            queryModStatus,
		ApplyMods:            applyGameMods,
		RestoreMods:          restoreGameMods,
		LoadPreferences:      config.LoadPreferences,
		SavePreferences:      config.SavePreferences,
		LoadCatalog:          loadCatalogIndex,
		RefreshCatalog:       refreshCatalogIndex,
		InspectCache:         inspectDownloadCache,
		ClearCache:           clearDownloadCache,
		ShadersDir:           resolveShadersDirForUI,
		ListInstalledShaders: listInstalledShadersForUI,
		InstallShaderPack:    installShaderPackForUI,
		RemoveShaderPack:     removeShaderPackForUI,
		UpdateShaderPacks:    updateShaderPacksForUI,
		OpenPath:             openPath,
		LogPath:              logPath,
	}
}

func scanLibraryForUI(ctx context.Context) ([]ui.GameEntry, error) {
	slog.Info("scanning Steam library")
	scanned, err := app.ScanLibrary(ctx, "")
	if err != nil {
		slog.Error("Steam library scan failed", "err", err)
		return nil, err
	}
	slog.Info("Steam library scan complete", "games", len(scanned))
	entries := make([]ui.GameEntry, len(scanned))
	for i, s := range scanned {
		drifted := s.Applied && s.Drift != nil && s.Drift.Drifted
		driftSummary := ""
		if drifted {
			driftSummary = s.Drift.Summary()
		}
		entries[i] = ui.GameEntry{
			Game:         s.Game,
			Analysis:     s.Analysis,
			RenoDX:       s.RenoDX,
			Drifted:      drifted,
			DriftSummary: driftSummary,
		}
	}
	return entries, nil
}

func resolveSolasBin() string {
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

func launchSteamGame(appID string) error {
	id := strings.TrimSpace(appID)
	if !isNumericAppID(id) {
		return fmt.Errorf("invalid Steam AppID %q", appID)
	}
	uri := "steam://rungameid/" + id
	var cmd *exec.Cmd
	if path, err := exec.LookPath("xdg-open"); err == nil {
		cmd = exec.Command(path, uri)
	} else if path, err := exec.LookPath("steam"); err == nil {
		cmd = exec.Command(path, uri)
	} else {
		return errors.New("neither xdg-open nor steam found in PATH")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if waitErr := cmd.Wait(); waitErr != nil {
			slog.Warn("launch Steam URI helper exited with error", "app_id", id, "err", waitErr)
		}
	}()
	return nil
}

func isNumericAppID(id string) bool {
	if id == "" {
		return false
	}
	for i := range len(id) {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
}

func openPath(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("no path available")
	}
	if dir, err := fetch.DefaultShadersDir(); err == nil && filepath.Clean(target) == filepath.Clean(dir) {
		if _, layoutErr := fetch.EnsureShadersLayout(dir); layoutErr != nil {
			slog.Warn("failed to initialize shared shaders layout", "dir", dir, "err", layoutErr)
		}
	}
	if _, err := os.Stat(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("path does not exist: %s", target)
		}
		return err
	}
	var cmd *exec.Cmd
	if bin, err := exec.LookPath("xdg-open"); err == nil {
		cmd = exec.Command(bin, target)
	} else if bin, err := exec.LookPath("gio"); err == nil {
		cmd = exec.Command(bin, "open", target)
	} else {
		return errors.New("neither xdg-open nor gio found in PATH")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if waitErr := cmd.Wait(); waitErr != nil {
			slog.Warn("open path helper exited with error", "target", target, "err", waitErr)
		}
	}()
	return nil
}

func loadCatalogIndex() (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	return c.Load()
}

func refreshCatalogIndex(ctx context.Context) (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		slog.Error("open catalog client failed", "err", err)
		return catalog.Index{}, err
	}
	slog.Info("refreshing release catalog")
	idx, err := c.Refresh(ctx)
	if err != nil {
		slog.Error("refresh release catalog failed", "err", err)
		return idx, err
	}
	slog.Info("refreshed release catalog", "reshade", len(idx.ReShade), "optiscaler", len(idx.OptiScaler), "renodx", len(idx.RenoDX), "shader_packs", len(idx.ShaderPacks))
	return idx, nil
}

func inspectDownloadCache() (fetch.CacheSummary, error) {
	c, err := fetch.DefaultClient()
	if err != nil {
		return fetch.CacheSummary{}, err
	}
	return c.InspectCache()
}

func clearDownloadCache() (int, error) {
	c, err := fetch.DefaultClient()
	if err != nil {
		return 0, err
	}
	return c.ClearCache()
}

func resolveShadersDirForUI() string {
	dir, err := fetch.DefaultShadersDir()
	if err != nil {
		return ""
	}
	return dir
}

func listInstalledShadersForUI() ([]fetch.InstalledShaderPack, error) {
	store, err := fetch.DefaultShaderStore()
	if err != nil {
		return nil, err
	}
	return store.ListInstalled()
}

func installShaderPackForUI(ctx context.Context, pack catalog.ShaderPack, allPacks []catalog.ShaderPack) ([]fetch.ShaderInstallResult, error) {
	store, err := fetch.DefaultShaderStore()
	if err != nil {
		return nil, err
	}
	return store.InstallWithRequired(ctx, pack, allPacks)
}

func removeShaderPackForUI(packID string) (int, error) {
	store, err := fetch.DefaultShaderStore()
	if err != nil {
		return 0, err
	}
	return store.Remove(packID)
}

func updateShaderPacksForUI(ctx context.Context, allPacks []catalog.ShaderPack) (fetch.ShaderUpdateSummary, error) {
	store, err := fetch.DefaultShaderStore()
	if err != nil {
		return fetch.ShaderUpdateSummary{}, err
	}
	return store.UpdateAll(ctx, allPacks)
}

func autoHookGame(entry ui.GameEntry) (steam.HookResult, error) {
	vdfPath := strings.TrimSpace(entry.Game.LocalConfigPath)
	if vdfPath == "" && strings.TrimSpace(entry.Game.SteamRoot) != "" {
		paths, err := steam.FindLocalConfigPaths(entry.Game.SteamRoot)
		if err != nil {
			return steam.HookResult{}, err
		}
		if len(paths) > 0 {
			vdfPath = paths[0]
		}
	}
	if vdfPath == "" {
		err := errors.New("no Steam localconfig.vdf found for this installation")
		slog.Error("auto-hook Steam failed", "app_id", entry.Game.AppID, "err", err)
		return steam.HookResult{}, err
	}
	res, err := steam.HookLocalConfig(vdfPath, entry.Game.AppID, resolveSolasBin())
	if err != nil {
		slog.Error("auto-hook Steam failed", "app_id", entry.Game.AppID, "vdf", vdfPath, "err", err)
		return steam.HookResult{}, err
	}
	slog.Info("auto-hook Steam complete", "app_id", entry.Game.AppID, "changed", res.Changed, "vdf", res.VDFPath)
	return res, nil
}

func queryModStatus(appID string) (ui.ModStatus, error) {
	mgr, err := app.OpenBackupManager("")
	if err != nil {
		return ui.ModStatus{}, err
	}
	state, err := mgr.Status(appID)
	if err != nil {
		return ui.ModStatus{}, err
	}
	return modStatusFromState(state), nil
}

func applyGameMods(ctx context.Context, entry ui.GameEntry, cfg config.GameConfig, allowAntiCheat bool) (ui.ApplyOutcome, error) {
	mgr, err := apply.OpenManager(apply.ManagerOptions{})
	if err != nil {
		return ui.ApplyOutcome{}, err
	}
	_, plan, renodxMatch := app.PrepareGamePlan(ctx, cfg, entry.Game, entry.Analysis, entry.RenoDX, false)
	res, err := mgr.Apply(ctx, apply.Request{
		AppID:          entry.Game.AppID,
		GameName:       entry.Game.Name,
		TargetDir:      entry.Analysis.TargetDir,
		PrefixPath:     entry.Game.PrefixPath,
		Arch:           entry.Analysis.Arch,
		Analysis:       entry.Analysis,
		Plan:           plan,
		RenoDXMatch:    renodxMatch,
		AllowAntiCheat: allowAntiCheat,
	})
	if err != nil {
		slog.Error("apply mods failed", "app_id", entry.Game.AppID, "game", entry.Game.Name, "err", err)
		return ui.ApplyOutcome{}, err
	}

	var refreshed *inspect.Analysis
	if entry.Game.InstallDir != "" {
		if a, aErr := inspect.Analyze(entry.Game.InstallDir); aErr == nil {
			refreshed = &a
		}
	}

	state, stateErr := mgr.Status(entry.Game.AppID)
	if stateErr != nil {
		slog.Warn("failed to refresh mod status after apply", "app_id", entry.Game.AppID, "err", stateErr)
	}
	msg := fmt.Sprintf("Applied mods to %s", entry.Game.Name)
	switch {
	case res.Restored:
		msg = fmt.Sprintf("Removed mods and restored %s", entry.Game.Name)
	case !res.Changed && res.ManifestPath == "":
		msg = "No file mods enabled to apply"
	case !res.Changed:
		msg = fmt.Sprintf("Mod files already up to date for %s", entry.Game.Name)
	}
	return ui.ApplyOutcome{
		Status:            modStatusFromState(state),
		Message:           msg,
		RefreshedAnalysis: refreshed,
	}, nil
}

func restoreGameMods(_ context.Context, entry ui.GameEntry) (ui.ApplyOutcome, error) {
	mgr, err := app.OpenBackupManager("")
	if err != nil {
		return ui.ApplyOutcome{}, err
	}
	_, err = mgr.Restore(entry.Game.AppID)
	if err != nil {
		if errors.Is(err, apply.ErrNotApplied) {
			return ui.ApplyOutcome{
				Status:  ui.ModStatus{Applied: false},
				Message: "No applied mods found to restore",
			}, nil
		}
		slog.Error("restore mods failed", "app_id", entry.Game.AppID, "game", entry.Game.Name, "err", err)
		return ui.ApplyOutcome{}, err
	}

	var refreshed *inspect.Analysis
	if entry.Game.InstallDir != "" {
		if a, aErr := inspect.Analyze(entry.Game.InstallDir); aErr == nil {
			refreshed = &a
		}
	}

	return ui.ApplyOutcome{
		Status:            ui.ModStatus{Applied: false},
		Message:           fmt.Sprintf("Restored original files for %s", entry.Game.Name),
		RefreshedAnalysis: refreshed,
	}, nil
}

func modStatusFromState(state apply.State) ui.ModStatus {
	if !state.Applied || state.Manifest == nil {
		return ui.ModStatus{Applied: false}
	}
	files := make([]string, len(state.Manifest.Files))
	for i, f := range state.Manifest.Files {
		files[i] = f.RelPath
	}
	sig := state.Manifest.ApplySignature
	if sig == "" {
		sig = state.Manifest.PlanSummary
	}
	status := ui.ModStatus{
		Applied:   true,
		Summary:   state.Manifest.PlanSummary,
		Signature: sig,
		Files:     files,
	}
	if state.IsDrifted() {
		status.Drifted = true
		status.DriftSummary = state.Drift.Summary()
		status.TargetDirMissing = state.Drift.TargetDirMissing
	}
	return status
}
