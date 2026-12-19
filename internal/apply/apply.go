package apply

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

var (
	// ErrNotApplied indicates no Solas backup manifest exists for the requested AppID.
	ErrNotApplied = errors.New("no applied Solas mods found for this game")
	// ErrAntiCheatBlocked indicates DLL injection was blocked because anti-cheat was detected
	// and AllowAntiCheat was not explicitly acknowledged.
	ErrAntiCheatBlocked = errors.New("anti-cheat detected; explicit confirmation is required before deploying DLL injection")
	// ErrArtifactUnavailable indicates a planned mod artifact could not be resolved.
	ErrArtifactUnavailable = errors.New("mod artifact unavailable")
	// ErrInvalidTargetDir indicates the target game directory does not exist or is not a directory.
	ErrInvalidTargetDir = errors.New("invalid game target directory")
)

// Manager executes transactional mod deployment and restoration using atomic backup manifests.
type Manager struct {
	BackupsDir string
	ShadersDir string
	Resolver   ArtifactResolver
	Now        func() time.Time
}

// ManagerOptions configures OpenManager when constructing a Manager with XDG defaults.
type ManagerOptions struct {
	BackupsDir        string
	ShadersDir        string
	CacheDir          string
	Store             *config.Store
	Catalog           *catalog.Client
	ReShadeVersion    string
	OptiScalerVersion string
}

// Request describes a planned mod deployment for a single Steam game.
type Request struct {
	AppID          string
	GameName       string
	TargetDir      string
	PrefixPath     string
	Arch           inspect.Arch
	Analysis       inspect.Analysis
	Plan           planner.Plan
	RenoDXMatch    *catalog.RenoDXMatch
	AllowAntiCheat bool
}

// ApplyResult summarizes the outcome of Manager.Apply.
type ApplyResult struct {
	AppID          string   `json:"app_id"`
	TargetDir      string   `json:"target_dir"`
	ManifestPath   string   `json:"manifest_path,omitempty"`
	Changed        bool     `json:"changed"`
	Restored       bool     `json:"restored,omitempty"`
	DeployedFiles  []string `json:"deployed_files,omitempty"`
	PatchedINIs    []string `json:"patched_inis,omitempty"`
	RemovedFiles   []string `json:"removed_files,omitempty"`
	UserRegUpdated bool     `json:"user_reg_updated,omitempty"`
	UserRegPath    string   `json:"user_reg_path,omitempty"`
	Summary        string   `json:"summary"`
}

// RestoreResult summarizes the outcome of Manager.Restore.
type RestoreResult struct {
	AppID           string   `json:"app_id"`
	TargetDir       string   `json:"target_dir,omitempty"`
	Restored        bool     `json:"restored"`
	RemovedFiles    []string `json:"removed_files,omitempty"`
	RestoredFiles   []string `json:"restored_files,omitempty"`
	UserRegReverted bool     `json:"user_reg_reverted,omitempty"`
	UserRegPath     string   `json:"user_reg_path,omitempty"`
}

// State reports whether Solas currently has an applied deployment manifest for a game.
type State struct {
	Applied      bool         `json:"applied"`
	Manifest     *Manifest    `json:"manifest,omitempty"`
	ManifestPath string       `json:"manifest_path,omitempty"`
	Drift        *DriftReport `json:"drift,omitempty"`
}

// IsDrifted reports whether this applied deployment has drifted from its recorded manifest.
func (s State) IsDrifted() bool {
	return s.Applied && s.Drift != nil && s.Drift.Drifted
}

// NewManager creates a Manager with explicit paths and artifact resolver.
func NewManager(backupsDir, shadersDir string, resolver ArtifactResolver) *Manager {
	return &Manager{
		BackupsDir: filepath.Clean(backupsDir),
		ShadersDir: filepath.Clean(shadersDir),
		Resolver:   resolver,
		Now:        time.Now,
	}
}

// OpenManager constructs a Manager using opts, falling back to standard XDG directories
// and persisted global preferences for any unset fields.
func OpenManager(opts ManagerOptions) (*Manager, error) {
	backupsDir := strings.TrimSpace(opts.BackupsDir)
	if backupsDir == "" {
		var err error
		backupsDir, err = DefaultBackupsDir()
		if err != nil {
			return nil, err
		}
	}
	shadersDir := strings.TrimSpace(opts.ShadersDir)
	if shadersDir == "" {
		var err error
		shadersDir, err = fetch.DefaultShadersDir()
		if err != nil {
			return nil, err
		}
	}
	var fetchClient *fetch.Client
	if cacheDir := strings.TrimSpace(opts.CacheDir); cacheDir != "" {
		fetchClient = fetch.NewClient(cacheDir)
	} else {
		var err error
		fetchClient, err = fetch.DefaultClient()
		if err != nil {
			return nil, err
		}
	}

	resolver := NewFetchResolver(fetchClient)
	if opts.Catalog != nil {
		resolver.Catalog = opts.Catalog
	} else if catClient, err := catalog.DefaultClient(); err == nil {
		resolver.Catalog = catClient
	} else {
		slog.Warn("failed to initialize catalog client for apply", "err", err)
	}

	rsVer := strings.TrimSpace(opts.ReShadeVersion)
	optiVer := strings.TrimSpace(opts.OptiScalerVersion)
	if rsVer == "" || optiVer == "" {
		var (
			prefs config.Preferences
			err   error
		)
		if opts.Store != nil {
			prefs, err = opts.Store.LoadPreferences()
		} else {
			prefs, err = config.LoadPreferences()
		}
		if err == nil {
			if rsVer == "" {
				rsVer = prefs.ReShadeVersion
			}
			if optiVer == "" {
				optiVer = prefs.OptiScalerVersion
			}
		} else {
			slog.Warn("failed to load preferences for apply", "err", err)
		}
	}
	resolver.ReShadeVersion = rsVer
	resolver.OptiScalerVersion = optiVer
	return NewManager(backupsDir, shadersDir, resolver), nil
}

// DefaultManager constructs a Manager using standard XDG directories and fetch.DefaultClient.
func DefaultManager() (*Manager, error) {
	return OpenManager(ManagerOptions{})
}

// Apply resolves artifacts, records an atomic backup manifest FIRST, deploys planned DLLs
// and INI patches atomically into TargetDir, and surgically updates Proton prefix user.reg.
func (m *Manager) Apply(ctx context.Context, req Request) (ApplyResult, error) {
	appID, err := config.ValidateAppID(req.AppID)
	if err != nil {
		return ApplyResult{}, err
	}

	unlock, err := m.lockApp(appID)
	if err != nil {
		return ApplyResult{}, err
	}
	defer unlock()

	targetDir := filepath.Clean(strings.TrimSpace(req.TargetDir))
	if targetDir == "" || targetDir == "." {
		return ApplyResult{}, fmt.Errorf("%w: target directory is empty", ErrInvalidTargetDir)
	}
	if fi, statErr := os.Stat(targetDir); statErr != nil || !fi.IsDir() {
		return ApplyResult{}, fmt.Errorf("%w: %s", ErrInvalidTargetDir, targetDir)
	}

	// Load existing deployment manifest if one already exists.
	prevManifest, prevErr := LoadManifest(m.BackupsDir, appID)
	if prevErr != nil && !errors.Is(prevErr, ErrNotApplied) {
		return ApplyResult{}, prevErr
	}

	// If no file mods are enabled in the plan: restore previous deployment if present, else no-op.
	if req.Plan.PrimaryProxy.Filename == "" {
		if prevManifest != nil {
			res, restoreErr := m.restoreLocked(appID)
			if restoreErr != nil {
				return ApplyResult{}, restoreErr
			}
			return ApplyResult{
				AppID:          appID,
				TargetDir:      res.TargetDir,
				Changed:        true,
				Restored:       true,
				RemovedFiles:   res.RemovedFiles,
				UserRegUpdated: res.UserRegReverted,
				UserRegPath:    res.UserRegPath,
				Summary:        "Removed deployed mods and restored original files",
			}, nil
		}
		return ApplyResult{
			AppID:     appID,
			TargetDir: targetDir,
			Changed:   false,
			Summary:   "No file mods enabled in plan",
		}, nil
	}

	// Safety invariant: block DLL injection when anti-cheat is detected unless explicitly confirmed.
	if (req.Analysis.HasAntiCheat() || req.Plan.HasWarningCode(planner.WarnAntiCheatDLLInjection)) && !req.AllowAntiCheat {
		return ApplyResult{}, ErrAntiCheatBlocked
	}

	arch := req.Arch
	if arch == "" || arch == inspect.ArchUnknown {
		arch = req.Analysis.Arch
	}
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	slog.Info("applying mods", "app_id", appID, "game", req.GameName, "target_dir", targetDir, "arch", arch, "plan", req.Plan.DLLChainSummary())

	// Collect all planned DLLs in deterministic order and validate filenames.
	plannedDLLs := collectPlannedDLLs(req.Plan)
	for _, pf := range plannedDLLs {
		if strings.ContainsAny(pf.Filename, "*?") {
			return ApplyResult{}, fmt.Errorf("%w: unresolved wildcard filename %q (%s)", ErrArtifactUnavailable, pf.Filename, pf.Provider)
		}
		if _, err := validateRelFilename(pf.Filename); err != nil {
			return ApplyResult{}, err
		}
	}

	// Resolve and verify ALL required source artifacts BEFORE touching TargetDir or backups.
	resolver := m.Resolver
	if resolver == nil {
		return ApplyResult{}, fmt.Errorf("%w: no artifact resolver configured", ErrArtifactUnavailable)
	}
	if req.RenoDXMatch != nil {
		if scoped, ok := resolver.(renoDXScopedResolver); ok {
			resolver = scoped.WithRenoDXMatch(req.RenoDXMatch)
		}
	}
	resolvedSources := make(map[string]string, len(plannedDLLs))
	var optiBundle *fetch.OptiScalerBundle
	if planUsesOptiScaler(plannedDLLs) {
		if br, ok := resolver.(OptiScalerBundleResolver); ok {
			// Check if a filename-specific override exists in FetchResolver before fetching a bundle.
			hasFilenameOverride := false
			if fr, ok := resolver.(*FetchResolver); ok {
				for _, pf := range plannedDLLs {
					if strings.EqualFold(pf.Provider, planner.ProviderOptiScaler) && pf.Role != planner.RoleSpoofing {
						if _, ok, _ := fr.lookupOverrideStrict(pf); ok {
							hasFilenameOverride = true
							break
						}
					}
				}
			}
			if !hasFilenameOverride {
				fetch.ReportProgress(ctx, fetch.Progress{Stage: "Resolving OptiScaler", Indeterminate: true})
				b, resolveErr := br.ResolveOptiScalerBundle(ctx, arch)
				if resolveErr != nil {
					return ApplyResult{}, resolveErr
				}
				optiBundle = &b
			}
		}
	}

	resolvedDLLs := make([]planner.PlannedFile, 0, len(plannedDLLs))
	for _, pf := range plannedDLLs {
		if pf.Role == planner.RoleSpoofing {
			if optiBundle != nil {
				if optiBundle.FakeNVAPIDLL != "" {
					resolvedDLLs = append(resolvedDLLs, pf)
					resolvedSources[strings.ToLower(pf.Filename)] = optiBundle.FakeNVAPIDLL
				}
				continue
			}
			fetch.ReportProgress(ctx, fetch.Progress{Stage: "Resolving " + pf.Provider, Indeterminate: true})
			srcPath, resolveErr := resolver.Resolve(ctx, pf, arch)
			if resolveErr != nil {
				// Optional bundled fakenvapi: skip cleanly when not provided by the resolver.
				continue
			}
			resolvedDLLs = append(resolvedDLLs, pf)
			resolvedSources[strings.ToLower(pf.Filename)] = srcPath
			continue
		}
		if optiBundle != nil && strings.EqualFold(pf.Provider, planner.ProviderOptiScaler) {
			resolvedDLLs = append(resolvedDLLs, pf)
			resolvedSources[strings.ToLower(pf.Filename)] = optiBundle.MainDLL.Path
			continue
		}
		fetch.ReportProgress(ctx, fetch.Progress{Stage: "Resolving " + pf.Provider, Indeterminate: true})
		srcPath, resolveErr := resolver.Resolve(ctx, pf, arch)
		if resolveErr != nil {
			return ApplyResult{}, resolveErr
		}
		resolvedDLLs = append(resolvedDLLs, pf)
		resolvedSources[strings.ToLower(pf.Filename)] = srcPath
	}
	plannedDLLs = resolvedDLLs

	// Append OptiScaler's bundled companion backend DLLs (libxess*, amd_fidelityfx_*) and
	// optional bundled fakenvapi (when DLSS spoofing is enabled) so they are backed up and deployed cleanly.
	if optiBundle != nil {
		for _, compName := range slices.Sorted(maps.Keys(optiBundle.CompanionDLLs)) {
			if _, err := validateRelFilename(compName); err != nil {
				return ApplyResult{}, err
			}
			key := strings.ToLower(compName)
			if _, exists := resolvedSources[key]; exists {
				continue
			}
			plannedDLLs = append(plannedDLLs, planner.PlannedFile{
				Filename: compName,
				Provider: planner.ProviderOptiScaler,
				Role:     "companion",
			})
			resolvedSources[key] = optiBundle.CompanionDLLs[compName]
		}
		if req.Plan.OptiScalerDLSSSpoof && optiBundle.FakeNVAPIDLL != "" {
			if _, exists := resolvedSources["nvapi64.dll"]; !exists {
				plannedDLLs = append(plannedDLLs, planner.PlannedFile{
					Filename: "nvapi64.dll",
					Provider: planner.ProviderOptiScaler,
					Role:     planner.RoleSpoofing,
				})
				resolvedSources["nvapi64.dll"] = optiBundle.FakeNVAPIDLL
			}
		}
	}

	// Compute planned INI edits (creating shared shaders layout if ReShade.ini is needed).
	plannedINIs, err := m.buildPlannedINIs(req.Plan, optiBundle)
	if err != nil {
		return ApplyResult{}, err
	}

	backupDir, err := BackupDir(m.BackupsDir, appID)
	if err != nil {
		return ApplyResult{}, err
	}
	backupFilesDir := filepath.Join(backupDir, "files")
	manifestPath, err := ManifestPath(m.BackupsDir, appID)
	if err != nil {
		return ApplyResult{}, err
	}

	// Index previous manifest files by exact RelPath on Linux so case-changing filenames
	// cleanly remove the old-case file instead of leaving it orphaned on disk.
	prevByRel := make(map[string]ManifestFile)
	if prevManifest != nil {
		if filepath.Clean(prevManifest.TargetDir) != targetDir {
			// TargetDir moved: cleanly restore old TargetDir before deploying to new TargetDir.
			if _, restoreErr := m.restoreLocked(appID); restoreErr != nil {
				return ApplyResult{}, fmt.Errorf("restore previous target directory before moving: %w", restoreErr)
			}
			prevManifest = nil
		} else {
			for _, f := range prevManifest.Files {
				prevByRel[f.RelPath] = f
			}
		}
	}

	now := m.now()

	// Stage backups for any pre-existing target files that are not yet backed up.
	fetch.ReportProgress(ctx, fetch.Progress{Stage: "Backing up original files", Indeterminate: true})
	stagedDLLs := make([]stagedDLL, 0, len(plannedDLLs))
	stagedINIs := make([]stagedINI, 0, len(plannedINIs))
	stager := newFileStager(targetDir, backupFilesDir, prevByRel, len(plannedDLLs)+len(plannedINIs))

	for _, pf := range plannedDLLs {
		mf, stageErr := stager.stageFile(pf.Filename, pf.Provider, pf.Role, false)
		if stageErr != nil {
			stager.cleanup(backupDir, prevManifest)
			return ApplyResult{}, stageErr
		}
		stagedDLLs = append(stagedDLLs, stagedDLL{
			file:     pf,
			srcPath:  resolvedSources[strings.ToLower(pf.Filename)],
			manifest: mf,
		})
	}
	for _, pi := range plannedINIs {
		mf, stageErr := stager.stageFile(pi.filename, "Solas", "ini", true)
		if stageErr != nil {
			stager.cleanup(backupDir, prevManifest)
			return ApplyResult{}, stageErr
		}
		stagedINIs = append(stagedINIs, stagedINI{
			plan:     pi,
			manifest: mf,
		})
	}

	// Track any obsolete files from a prior apply that are no longer in the new plan.
	var obsoleteFiles []ManifestFile
	if prevManifest != nil {
		for _, prev := range prevManifest.Files {
			if !stager.activeSet[prev.RelPath] {
				obsoleteFiles = append(obsoleteFiles, prev)
			}
		}
	}

	// Prepare surgical user.reg edit (without writing user.reg yet).
	hadPrevUserRegBackup := prevManifest != nil && prevManifest.UserReg != nil && prevManifest.UserReg.BackupFile != ""
	userRegPlan, err := prepareUserReg(req.PrefixPath, req.Plan.DLLOverrides, prevManifest, backupDir, now)
	if err != nil {
		stager.cleanup(backupDir, prevManifest)
		return ApplyResult{}, err
	}
	if !hadPrevUserRegBackup && userRegPlan.transitionManifest != nil && userRegPlan.transitionManifest.BackupFile != "" {
		stager.trackBackup(filepath.Join(backupDir, userRegPlan.transitionManifest.BackupFile))
	}

	applySig := req.Plan.ApplySignature()
	if fr, ok := resolver.(*FetchResolver); ok {
		applySig = req.Plan.ApplySignatureWithVersions(fr.ReShadeVersion, fr.OptiScalerVersion)
	}

	// SAFETY INVARIANT: Atomically persist the backup manifest BEFORE modifying any file in TargetDir or user.reg!
	transitionFiles := append(collectStagedManifestFiles(stagedDLLs, stagedINIs), obsoleteFiles...)

	transitionManifest := Manifest{
		Version:        ManifestVersion,
		AppID:          appID,
		GameName:       req.GameName,
		TargetDir:      targetDir,
		AppliedAt:      now.UTC(),
		PlanSummary:    req.Plan.DLLChainSummary(),
		ApplySignature: applySig,
		Files:          transitionFiles,
		UserReg:        userRegPlan.transitionManifest,
	}
	if err := SaveManifest(m.BackupsDir, transitionManifest); err != nil {
		stager.cleanup(backupDir, prevManifest)
		return ApplyResult{}, fmt.Errorf("persist backup manifest before apply: %w", err)
	}

	// Execute mutations; roll back on error if this was a fresh apply.
	fetch.ReportProgress(ctx, fetch.Progress{Stage: "Deploying mod files", Indeterminate: true})
	res := ApplyResult{
		AppID:        appID,
		TargetDir:    targetDir,
		ManifestPath: manifestPath,
		Summary:      req.Plan.DLLChainSummary(),
	}

	// 1. Deploy DLLs atomically (skip write when target hash already matches source).
	if err := deployStagedDLLs(targetDir, stagedDLLs, &res); err != nil {
		return m.rollbackIfFresh(appID, prevManifest, err)
	}

	// 2. Surgically patch planned INI files atomically (seeding from archive template only if missing).
	if err := patchStagedINIs(targetDir, stagedINIs, &res); err != nil {
		return m.rollbackIfFresh(appID, prevManifest, err)
	}

	// 3. Clean up obsolete files from prior deployment (restore originals or remove created files).
	var obsoleteBackupsToRemove []string
	for _, obs := range obsoleteFiles {
		obsTarget := filepath.Join(targetDir, obs.RelPath)
		if err := restoreOneFile(obsTarget, backupFilesDir, obs); err != nil {
			return ApplyResult{}, fmt.Errorf("clean up obsolete file %s: %w", obs.RelPath, err)
		}
		if obs.BackupFile != "" {
			obsoleteBackupsToRemove = append(obsoleteBackupsToRemove, filepath.Join(backupFilesDir, obs.BackupFile))
		}
		res.RemovedFiles = append(res.RemovedFiles, obs.RelPath)
		res.Changed = true
	}

	// 4. Write surgical user.reg patch atomically when changed, and revert previous prefix if moved.
	if userRegPlan.oldRegPath != "" && len(userRegPlan.oldRegEntries) > 0 {
		if reverted, revErr := revertUserRegFile(userRegPlan.oldRegPath, userRegPlan.oldRegEntries); revErr != nil {
			slog.Warn("failed to revert previous prefix user.reg after prefix move", "app_id", appID, "path", userRegPlan.oldRegPath, "err", revErr)
		} else if reverted {
			res.Changed = true
		}
	}
	if userRegPlan.writeNeeded {
		if err := config.WriteFileAtomic(userRegPlan.path, []byte(userRegPlan.patchedContent), userRegPlan.perm); err != nil {
			return m.rollbackIfFresh(appID, prevManifest, fmt.Errorf("write %s: %w", userRegPlan.path, err))
		}
		res.UserRegUpdated = true
		res.UserRegPath = userRegPlan.path
		res.Changed = true
	} else if userRegPlan.path != "" {
		res.UserRegPath = userRegPlan.path
	}

	// 5. Commit final manifest with updated AppliedSHA256 and active entries only.
	finalManifest := Manifest{
		Version:        ManifestVersion,
		AppID:          appID,
		GameName:       req.GameName,
		TargetDir:      targetDir,
		AppliedAt:      now.UTC(),
		PlanSummary:    req.Plan.DLLChainSummary(),
		ApplySignature: applySig,
		Files:          collectStagedManifestFiles(stagedDLLs, stagedINIs),
		UserReg:        userRegPlan.finalManifest,
	}
	if err := SaveManifest(m.BackupsDir, finalManifest); err != nil {
		return m.rollbackIfFresh(appID, prevManifest, fmt.Errorf("finalize backup manifest: %w", err))
	}

	// Delete obsolete backups only after finalManifest no longer references them.
	for _, backupPath := range obsoleteBackupsToRemove {
		_ = os.Remove(backupPath)
	}

	slog.Info("applied mods",
		"app_id", appID,
		"changed", res.Changed,
		"deployed", len(res.DeployedFiles),
		"patched_inis", len(res.PatchedINIs),
		"removed", len(res.RemovedFiles),
		"user_reg_updated", res.UserRegUpdated,
	)
	return res, nil
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
