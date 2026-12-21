package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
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
		HookCommand:          func() string { return steam.HookCommand(app.ResolveSolasBin()) },
		AutoHook:             autoHookGame,
		AutoUnhook:           autoUnhookGame,
		ModStatus:            queryModStatus,
		ApplyMods:            applyGameMods,
		RestoreMods:          restoreGameMods,
		LoadPreferences:      config.LoadPreferences,
		SavePreferences:      config.SavePreferences,
		LoadCatalog:          loadCatalogIndex,
		RefreshCatalog:       refreshCatalogIndex,
		InspectCache:         inspectDownloadCache,
		DeleteCacheFile:      deleteDownloadCacheFile,
		ClearCache:           clearDownloadCache,
		ShadersDir:           resolveShadersDirForUI,
		OpenShadersDir:       openShadersDir,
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
			Luma:         s.Luma,
			Configured:   s.Configured,
			Applied:      s.Applied,
			Drifted:      drifted,
			DriftSummary: driftSummary,
		}
	}
	return entries, nil
}

func launchSteamGame(appID string) error {
	id := strings.TrimSpace(appID)
	if !isNumericAppID(id) {
		return fmt.Errorf("invalid Steam AppID %q", appID)
	}
	uri := "steam://rungameid/" + id
	return spawnDetached("launch Steam URI helper", "app_id", id,
		detachedCmd{bin: "xdg-open", args: []string{uri}},
		detachedCmd{bin: "steam", args: []string{uri}},
	)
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

func openShadersDir() error {
	dir, err := fetch.DefaultShadersDir()
	if err != nil {
		return err
	}
	if _, layoutErr := fetch.EnsureShadersLayout(dir); layoutErr != nil {
		slog.Warn("failed to initialize shared shaders layout", "dir", dir, "err", layoutErr)
	}
	return openPath(dir)
}

func openPath(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("no path available")
	}
	if _, err := os.Stat(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("path does not exist: %s", target)
		}
		return err
	}
	return spawnDetached("open path helper", "target", target,
		detachedCmd{bin: "xdg-open", args: []string{target}},
		detachedCmd{bin: "gio", args: []string{"open", target}},
	)
}

type detachedCmd struct {
	bin  string
	args []string
}

func spawnDetached(label, attrKey, attrVal string, candidates ...detachedCmd) error {
	var names []string
	for _, cand := range candidates {
		names = append(names, cand.bin)
		bin, err := exec.LookPath(cand.bin)
		if err != nil {
			continue
		}
		cmd := exec.Command(bin, cand.args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() {
			if waitErr := cmd.Wait(); waitErr != nil {
				slog.Warn(label+" exited with error", attrKey, attrVal, "err", waitErr)
			}
		}()
		return nil
	}
	return fmt.Errorf("none of %s found in PATH", strings.Join(names, ", "))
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
	slog.Info("refreshed release catalog", "reshade", len(idx.ReShade), "optiscaler", len(idx.OptiScaler), "specialk", len(idx.SpecialK), "renodx", len(idx.RenoDX), "luma", len(idx.Luma), "shader_packs", len(idx.ShaderPacks))
	return idx, nil
}

func inspectDownloadCache() (fetch.CacheSummary, error) {
	c, err := fetch.DefaultClient()
	if err != nil {
		return fetch.CacheSummary{}, err
	}
	c.RemoveLegacyExtracted()
	return c.InspectCache()
}

func deleteDownloadCacheFile(name string) error {
	c, err := fetch.DefaultClient()
	if err != nil {
		return err
	}
	return c.DeleteCachedFile(name)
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
	store, err := config.DefaultStore()
	if err != nil {
		slog.Warn("failed to open config store for hook backup", "app_id", entry.Game.AppID, "err", err)
	}
	res, err := app.HookLocalConfigForGame(store, entry.Game, app.ResolveSolasBin())
	if err != nil {
		slog.Error("auto-hook Steam failed", "app_id", entry.Game.AppID, "err", err)
		return steam.HookResult{}, err
	}
	slog.Info("auto-hook Steam complete", "app_id", entry.Game.AppID, "changed", res.Changed, "vdf", res.VDFPath)
	return res, nil
}

func autoUnhookGame(entry ui.GameEntry) (steam.HookResult, error) {
	store, err := config.DefaultStore()
	if err != nil {
		slog.Warn("failed to open config store for unhook restore", "app_id", entry.Game.AppID, "err", err)
	}
	res, err := app.UnhookLocalConfigForGame(store, entry.Game, false)
	if err != nil {
		slog.Error("auto-unhook Steam failed", "app_id", entry.Game.AppID, "err", err)
		return steam.HookResult{}, err
	}
	slog.Info("auto-unhook Steam complete", "app_id", entry.Game.AppID, "changed", res.Changed, "vdf", res.VDFPath)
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
	out, err := app.ApplyGameMods(ctx, app.ApplyModsOptions{
		Game:            entry.Game,
		Analysis:        entry.Analysis,
		Config:          cfg,
		ExistingRenoDX:  entry.RenoDX,
		ExistingLuma:    entry.Luma,
		AllowAntiCheat:  allowAntiCheat,
		RefreshAnalysis: true,
		FetchStatus:     true,
	})
	if err != nil {
		slog.Error("apply mods failed", "app_id", entry.Game.AppID, "game", entry.Game.Name, "err", err)
		return ui.ApplyOutcome{}, err
	}

	res := out.Result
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
		Status:            modStatusFromState(out.Status),
		Message:           msg,
		RefreshedAnalysis: out.RefreshedAnalysis,
	}, nil
}

func restoreGameMods(ctx context.Context, entry ui.GameEntry) (ui.ApplyOutcome, error) {
	store, storeErr := config.DefaultStore()
	if storeErr != nil {
		slog.Warn("failed to open config store for post-restore update", "app_id", entry.Game.AppID, "err", storeErr)
	}
	out, err := app.RestoreGameMods(ctx, app.RestoreModsOptions{
		Game:            entry.Game,
		Store:           store,
		ClearConfigMods: true,
		RefreshAnalysis: true,
	})
	if err != nil {
		slog.Error("restore mods failed", "app_id", entry.Game.AppID, "game", entry.Game.Name, "err", err)
		return ui.ApplyOutcome{}, err
	}
	if out.NotApplied {
		return ui.ApplyOutcome{
			Status:  ui.ModStatus{Applied: false},
			Message: "No applied mods found to restore",
		}, nil
	}

	return ui.ApplyOutcome{
		Status:            ui.ModStatus{Applied: false},
		Message:           fmt.Sprintf("Restored original files for %s", entry.Game.Name),
		RefreshedAnalysis: out.RefreshedAnalysis,
		UpdatedConfig:     out.UpdatedConfig,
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
		TargetDir: state.Manifest.TargetDir,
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
