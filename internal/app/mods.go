package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

// ApplyModsOptions configures shared mod-apply orchestration across CLI and GUI.
type ApplyModsOptions struct {
	Game            steam.Game
	Analysis        inspect.Analysis
	Config          config.GameConfig
	Prepared        *PreparedPlan
	ExistingRenoDX  *catalog.RenoDXMatch
	ExistingLuma    *catalog.LumaMatch
	AllowAntiCheat  bool
	ManagerOpts     apply.ManagerOptions
	PersistProxy    bool
	RefreshAnalysis bool
	FetchStatus     bool
}

// ApplyModsResult captures the outcome of ApplyGameMods.
type ApplyModsResult struct {
	Prepared          PreparedPlan
	Result            apply.ApplyResult
	Status            apply.State
	RefreshedAnalysis *inspect.Analysis
	PersistedProxy    string
	ProxySaveErr      error
}

// ApplyGameMods runs the shared plan -> open manager -> apply -> optional proxy persistence /
// analysis refresh / status query pipeline used by both CLI and GUI.
func ApplyGameMods(ctx context.Context, opts ApplyModsOptions) (ApplyModsResult, error) {
	savedCfg := opts.Config
	var prepared PreparedPlan
	if opts.Prepared != nil {
		prepared = *opts.Prepared
	} else {
		prepared = PrepareGamePlan(ctx, opts.Config, opts.Game, opts.Analysis, opts.ExistingRenoDX, opts.ExistingLuma, false)
	}

	mgr, err := apply.OpenManager(opts.ManagerOpts)
	if err != nil {
		return ApplyModsResult{Prepared: prepared}, err
	}

	res, err := mgr.Apply(ctx, apply.Request{
		AppID:          opts.Game.AppID,
		GameName:       opts.Game.Name,
		TargetDir:      prepared.Analysis.TargetDir,
		PrefixPath:     opts.Game.PrefixPath,
		Arch:           prepared.Analysis.Arch,
		Analysis:       prepared.Analysis,
		Plan:           prepared.Plan,
		RenoDXMatch:    prepared.RenoDX,
		LumaMatch:      prepared.Luma,
		AllowAntiCheat: opts.AllowAntiCheat,
	})
	if err != nil {
		return ApplyModsResult{Prepared: prepared}, err
	}

	out := ApplyModsResult{
		Prepared: prepared,
		Result:   res,
	}

	if opts.PersistProxy && opts.ManagerOpts.Store != nil {
		persistedProxy, persistedAuto := planner.ResolvePersistedProxyState(savedCfg, savedCfg.Mods, prepared.Analysis)
		if persistedProxy != savedCfg.Mods.ProxyDLL || persistedAuto != savedCfg.Mods.ProxyDLLAuto {
			savedCfg.Mods.ProxyDLL = persistedProxy
			savedCfg.Mods.ProxyDLLAuto = persistedAuto
			out.PersistedProxy = persistedProxy
			if saveErr := opts.ManagerOpts.Store.Save(savedCfg); saveErr != nil {
				out.ProxySaveErr = saveErr
			}
		}
	}

	if opts.RefreshAnalysis && opts.Game.InstallDir != "" {
		if a, aErr := inspect.AnalyzeContext(ctx, opts.Game.InstallDir); aErr == nil {
			if savedCfg.TargetExe != "" {
				a, _ = a.ResolveTarget(savedCfg.TargetExe)
			}
			populatePrefixRuntime(&a, opts.Game.PrefixPath)
			out.RefreshedAnalysis = &a
		}
	}

	if opts.FetchStatus {
		state, stateErr := mgr.Status(opts.Game.AppID)
		if stateErr != nil {
			slog.Warn("failed to refresh mod status after apply", "app_id", opts.Game.AppID, "err", stateErr)
		} else {
			out.Status = state
		}
	}

	return out, nil
}

// RestoreModsOptions configures shared mod-restore orchestration across CLI and GUI.
type RestoreModsOptions struct {
	Game            steam.Game
	BackupDir       string
	Store           *config.Store
	ClearConfigMods bool
	RefreshAnalysis bool
}

// RestoreModsResult captures the outcome of RestoreGameMods.
type RestoreModsResult struct {
	Result            apply.RestoreResult
	NotApplied        bool
	UpdatedConfig     *config.GameConfig
	RefreshedAnalysis *inspect.Analysis
}

// RestoreGameMods restores backed-up files for opts.Game, optionally clears enabled mods in
// opts.Store, and optionally re-analyzes the install directory with TargetExe preserved.
func RestoreGameMods(ctx context.Context, opts RestoreModsOptions) (RestoreModsResult, error) {
	mgr, err := OpenBackupManager(opts.BackupDir)
	if err != nil {
		return RestoreModsResult{}, err
	}

	res, err := mgr.Restore(opts.Game.AppID)
	if err != nil {
		if errors.Is(err, apply.ErrNotApplied) {
			return RestoreModsResult{
				Result:     apply.RestoreResult{AppID: opts.Game.AppID, Restored: false},
				NotApplied: true,
			}, nil
		}
		return RestoreModsResult{}, err
	}

	out := RestoreModsResult{Result: res}

	var targetExe string
	if opts.Store != nil {
		if cfg, exists, loadErr := opts.Store.Load(opts.Game.AppID); loadErr == nil {
			targetExe = cfg.TargetExe
			if opts.ClearConfigMods && exists {
				cfg.ClearMods()
				if saveErr := opts.Store.Save(cfg); saveErr != nil {
					slog.Warn("failed to save cleared mods config after restore", "app_id", opts.Game.AppID, "err", saveErr)
				}
				out.UpdatedConfig = &cfg
			}
		}
	}

	if opts.RefreshAnalysis && opts.Game.InstallDir != "" {
		if a, aErr := inspect.AnalyzeContext(ctx, opts.Game.InstallDir); aErr == nil {
			if targetExe != "" {
				a, _ = a.ResolveTarget(targetExe)
			}
			populatePrefixRuntime(&a, opts.Game.PrefixPath)
			out.RefreshedAnalysis = &a
		}
	}

	return out, nil
}
