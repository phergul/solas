package apply

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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

// Request describes a planned mod deployment for a single Steam game.
type Request struct {
	AppID          string
	GameName       string
	TargetDir      string
	PrefixPath     string
	Arch           inspect.Arch
	Analysis       inspect.Analysis
	Plan           planner.Plan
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
	Applied      bool      `json:"applied"`
	Manifest     *Manifest `json:"manifest,omitempty"`
	ManifestPath string    `json:"manifest_path,omitempty"`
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

// DefaultManager constructs a Manager using standard XDG directories and fetch.DefaultClient.
func DefaultManager() (*Manager, error) {
	backupsDir, err := DefaultBackupsDir()
	if err != nil {
		return nil, err
	}
	shadersDir, err := fetch.DefaultShadersDir()
	if err != nil {
		return nil, err
	}
	fetchClient, err := fetch.DefaultClient()
	if err != nil {
		return nil, err
	}
	resolver := NewFetchResolver(fetchClient)
	if catClient, err := catalog.DefaultClient(); err == nil {
		resolver.Catalog = catClient
	}
	if settings, err := config.LoadSettings(); err == nil {
		resolver.ReShadeVersion = settings.ReShadeVersion
		resolver.OptiScalerVersion = settings.OptiScalerVersion
	}
	return NewManager(backupsDir, shadersDir, resolver), nil
}

// Apply resolves artifacts, records an atomic backup manifest FIRST, deploys planned DLLs
// and INI patches atomically into TargetDir, and surgically updates Proton prefix user.reg.
func (m *Manager) Apply(ctx context.Context, req Request) (ApplyResult, error) {
	appID, err := validateAppID(req.AppID)
	if err != nil {
		return ApplyResult{}, err
	}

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
			res, restoreErr := m.Restore(appID)
			if restoreErr != nil {
				return ApplyResult{}, restoreErr
			}
			return ApplyResult{
				AppID:           appID,
				TargetDir:       res.TargetDir,
				Changed:         true,
				Restored:        true,
				RemovedFiles:    res.RemovedFiles,
				UserRegUpdated:  res.UserRegReverted,
				UserRegPath:     res.UserRegPath,
				Summary:         "Removed deployed mods and restored original files",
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
	if (req.Analysis.HasAntiCheat() || req.Plan.HasWarningCode("anti_cheat_dll_injection")) && !req.AllowAntiCheat {
		return ApplyResult{}, ErrAntiCheatBlocked
	}

	arch := req.Arch
	if arch == "" || arch == inspect.ArchUnknown {
		arch = req.Analysis.Arch
	}
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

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
	if m.Resolver == nil {
		return ApplyResult{}, fmt.Errorf("%w: no artifact resolver configured", ErrArtifactUnavailable)
	}
	resolvedSources := make(map[string]string, len(plannedDLLs))
	var optiBundle *fetch.OptiScalerBundle
	if planUsesOptiScaler(plannedDLLs) {
		if br, ok := m.Resolver.(OptiScalerBundleResolver); ok {
			b, resolveErr := br.ResolveOptiScalerBundle(ctx, arch)
			if resolveErr != nil {
				return ApplyResult{}, resolveErr
			}
			optiBundle = &b
		}
	}

	for _, pf := range plannedDLLs {
		if optiBundle != nil && strings.EqualFold(pf.Provider, "OptiScaler") {
			resolvedSources[strings.ToLower(pf.Filename)] = optiBundle.MainDLL.Path
			continue
		}
		srcPath, resolveErr := m.Resolver.Resolve(ctx, pf, arch)
		if resolveErr != nil {
			return ApplyResult{}, resolveErr
		}
		resolvedSources[strings.ToLower(pf.Filename)] = srcPath
	}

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
				Provider: "OptiScaler",
				Role:     "companion",
			})
			resolvedSources[key] = optiBundle.CompanionDLLs[compName]
		}
		if req.Plan.OptiScalerDLSSSpoof && optiBundle.FakeNVAPIDLL != "" {
			if _, exists := resolvedSources["nvapi64.dll"]; !exists {
				plannedDLLs = append(plannedDLLs, planner.PlannedFile{
					Filename: "nvapi64.dll",
					Provider: "OptiScaler",
					Role:     "spoofing",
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

	// Index previous manifest files so re-apply NEVER clobbers original pre-Solas backups.
	prevByLower := make(map[string]ManifestFile)
	if prevManifest != nil {
		if filepath.Clean(prevManifest.TargetDir) != targetDir {
			// TargetDir moved: cleanly restore old TargetDir before deploying to new TargetDir.
			if _, restoreErr := m.Restore(appID); restoreErr != nil {
				return ApplyResult{}, fmt.Errorf("restore previous target directory before moving: %w", restoreErr)
			}
			prevManifest = nil
		} else {
			for _, f := range prevManifest.Files {
				prevByLower[strings.ToLower(f.RelPath)] = f
			}
		}
	}

	now := m.now()

	// Stage backups for any pre-existing target files that are not yet backed up.
	activeFiles := make([]ManifestFile, 0, len(plannedDLLs)+len(plannedINIs))
	activeSet := make(map[string]bool, len(plannedDLLs)+len(plannedINIs))

	stageFile := func(relPath, provider, role string, isINI bool) (ManifestFile, error) {
		key := strings.ToLower(relPath)
		activeSet[key] = true

		if prev, ok := prevByLower[key]; ok {
			prev.RelPath = relPath
			prev.Provider = provider
			prev.Role = role
			return prev, nil
		}

		dstPath := filepath.Join(targetDir, relPath)
		fi, statErr := os.Stat(dstPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return ManifestFile{
					RelPath:  relPath,
					Action:   ActionCreated,
					Provider: provider,
					Role:     role,
				}, nil
			}
			return ManifestFile{}, fmt.Errorf("stat target file %s: %w", dstPath, statErr)
		}
		if fi.IsDir() {
			return ManifestFile{}, fmt.Errorf("target path %s is a directory", dstPath)
		}

		backupName := relPath
		backupDst := filepath.Join(backupFilesDir, backupName)
		origSHA, copyErr := copyFileAtomic(dstPath, backupDst, fi.Mode().Perm())
		if copyErr != nil {
			return ManifestFile{}, fmt.Errorf("backup original %s: %w", relPath, copyErr)
		}
		action := ActionReplaced
		if isINI {
			action = ActionPatched
		}
		return ManifestFile{
			RelPath:        relPath,
			Action:         action,
			Provider:       provider,
			Role:           role,
			BackupFile:     backupName,
			OriginalSHA256: origSHA,
			OriginalMode:   fi.Mode().Perm(),
		}, nil
	}

	for _, pf := range plannedDLLs {
		mf, stageErr := stageFile(pf.Filename, pf.Provider, pf.Role, false)
		if stageErr != nil {
			return ApplyResult{}, stageErr
		}
		activeFiles = append(activeFiles, mf)
	}
	for _, pi := range plannedINIs {
		mf, stageErr := stageFile(pi.filename, "Solas", "ini", true)
		if stageErr != nil {
			return ApplyResult{}, stageErr
		}
		activeFiles = append(activeFiles, mf)
	}

	// Track any obsolete files from a prior apply that are no longer in the new plan.
	var obsoleteFiles []ManifestFile
	if prevManifest != nil {
		for _, prev := range prevManifest.Files {
			if !activeSet[strings.ToLower(prev.RelPath)] {
				obsoleteFiles = append(obsoleteFiles, prev)
			}
		}
	}

	// Prepare surgical user.reg edit (without writing user.reg yet).
	userRegPlan, err := prepareUserReg(req.PrefixPath, req.Plan.DLLOverrides, prevManifest, backupDir, now)
	if err != nil {
		return ApplyResult{}, err
	}

	// SAFETY INVARIANT: Atomically persist the backup manifest BEFORE modifying any file in TargetDir or user.reg!
	transitionFiles := make([]ManifestFile, 0, len(activeFiles)+len(obsoleteFiles))
	transitionFiles = append(transitionFiles, activeFiles...)
	transitionFiles = append(transitionFiles, obsoleteFiles...)

	transitionManifest := Manifest{
		Version:        ManifestVersion,
		AppID:          appID,
		GameName:       req.GameName,
		TargetDir:      targetDir,
		AppliedAt:      now.UTC(),
		PlanSummary:    req.Plan.DLLChainSummary(),
		ApplySignature: req.Plan.ApplySignature(),
		Files:          transitionFiles,
		UserReg:        userRegPlan.transitionManifest,
	}
	if err := SaveManifest(m.BackupsDir, transitionManifest); err != nil {
		return ApplyResult{}, fmt.Errorf("persist backup manifest before apply: %w", err)
	}

	// Execute mutations; roll back on error if this was a fresh apply.
	res := ApplyResult{
		AppID:        appID,
		TargetDir:    targetDir,
		ManifestPath: manifestPath,
		Summary:      req.Plan.DLLChainSummary(),
	}

	rollbackIfFresh := func(applyErr error) (ApplyResult, error) {
		if prevManifest == nil {
			_, _ = m.Restore(appID)
		}
		return ApplyResult{}, applyErr
	}

	// 1. Deploy DLLs atomically (skip write when target hash already matches source).
	for i := range plannedDLLs {
		pf := plannedDLLs[i]
		srcPath := resolvedSources[strings.ToLower(pf.Filename)]
		dstPath := filepath.Join(targetDir, pf.Filename)

		// Skip pre-hashing when destination is missing or its size differs from source.
		if dstInfo, dstErr := os.Stat(dstPath); dstErr == nil && !dstInfo.IsDir() {
			if srcInfo, srcErr := os.Stat(srcPath); srcErr == nil && srcInfo.Size() == dstInfo.Size() {
				srcSHA, hashErr := fileSHA256(srcPath)
				if hashErr != nil {
					return rollbackIfFresh(fmt.Errorf("hash resolved artifact %s: %w", srcPath, hashErr))
				}
				if existingSHA, err := fileSHA256(dstPath); err == nil && existingSHA == srcSHA {
					activeFiles[i].AppliedSHA256 = existingSHA
					res.DeployedFiles = append(res.DeployedFiles, pf.Filename)
					continue
				}
			}
		}

		appliedSHA, err := copyFileAtomic(srcPath, dstPath, 0o644)
		if err != nil {
			return rollbackIfFresh(fmt.Errorf("deploy %s: %w", pf.Filename, err))
		}
		activeFiles[i].AppliedSHA256 = appliedSHA
		res.DeployedFiles = append(res.DeployedFiles, pf.Filename)
		res.Changed = true
	}

	// 2. Surgically patch planned INI files atomically (seeding from archive template only if missing).
	iniOffset := len(plannedDLLs)
	for i, pi := range plannedINIs {
		dstPath := filepath.Join(targetDir, pi.filename)
		var existing string
		perm := os.FileMode(0o644)
		fileExisted := false
		if fi, statErr := os.Stat(dstPath); statErr == nil && !fi.IsDir() {
			raw, readErr := os.ReadFile(dstPath)
			if readErr != nil {
				return rollbackIfFresh(fmt.Errorf("read %s: %w", dstPath, readErr))
			}
			existing = string(raw)
			perm = fi.Mode().Perm()
			fileExisted = true
		} else if pi.templatePath != "" {
			raw, readErr := os.ReadFile(pi.templatePath)
			if readErr != nil {
				return rollbackIfFresh(fmt.Errorf("read template %s: %w", pi.templatePath, readErr))
			}
			existing = string(raw)
		}

		patched, iniChanged := PatchINIContent(existing, pi.settings)
		finalBytes := []byte(patched)
		if !fileExisted || iniChanged {
			if err := writeFileAtomic(dstPath, finalBytes, perm); err != nil {
				return rollbackIfFresh(fmt.Errorf("write %s: %w", dstPath, err))
			}
			res.Changed = true
		}
		sum := sha256.Sum256(finalBytes)
		activeFiles[iniOffset+i].AppliedSHA256 = hex.EncodeToString(sum[:])
		res.PatchedINIs = append(res.PatchedINIs, pi.filename)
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

	// 4. Write surgical user.reg patch atomically when changed.
	if userRegPlan.writeNeeded {
		if err := writeFileAtomic(userRegPlan.path, []byte(userRegPlan.patchedContent), userRegPlan.perm); err != nil {
			return rollbackIfFresh(fmt.Errorf("write %s: %w", userRegPlan.path, err))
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
		ApplySignature: req.Plan.ApplySignature(),
		Files:          activeFiles,
		UserReg:        userRegPlan.finalManifest,
	}
	if err := SaveManifest(m.BackupsDir, finalManifest); err != nil {
		return ApplyResult{}, fmt.Errorf("finalize backup manifest: %w", err)
	}

	// Delete obsolete backups only after finalManifest no longer references them.
	for _, backupPath := range obsoleteBackupsToRemove {
		_ = os.Remove(backupPath)
	}

	return res, nil
}

type plannedINI struct {
	filename     string
	templatePath string
	settings     []INISetting
}

func (m *Manager) buildPlannedINIs(plan planner.Plan, optiBundle *fetch.OptiScalerBundle) ([]plannedINI, error) {
	if len(plan.INIEdits) == 0 {
		return nil, nil
	}

	var out []plannedINI
	for _, edit := range plan.INIEdits {
		filename, err := validateRelFilename(edit.File)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(filename) {
		case "reshade.ini":
			var shaders fetch.ShadersPaths
			if strings.TrimSpace(m.ShadersDir) != "" {
				shaders, err = fetch.EnsureShadersLayout(m.ShadersDir)
				if err != nil {
					return nil, err
				}
			}
			addonsEnabled := planUsesReShadeAddons(plan)
			out = append(out, plannedINI{
				filename: filename,
				settings: ReShadeINISettings(shaders, addonsEnabled),
			})
		case "optiscaler.ini":
			loadReShade := plan.OptiScalerLoadReShade || strings.Contains(strings.ToLower(edit.Summary), "loadreshade=true")
			var templatePath string
			if optiBundle != nil {
				templatePath = optiBundle.DefaultINI
			}
			out = append(out, plannedINI{
				filename:     filename,
				templatePath: templatePath,
				settings:     OptiScalerINISettings(loadReShade),
			})
		}
	}

	if plan.OptiScalerDLSSSpoof && optiBundle != nil && optiBundle.FakeNVAPIINI != "" {
		out = append(out, plannedINI{
			filename:     "fakenvapi.ini",
			templatePath: optiBundle.FakeNVAPIINI,
		})
	}
	return out, nil
}

func planUsesOptiScaler(files []planner.PlannedFile) bool {
	for _, f := range files {
		if strings.EqualFold(f.Provider, "OptiScaler") {
			return true
		}
	}
	return false
}

func planUsesReShadeAddons(plan planner.Plan) bool {
	if strings.EqualFold(plan.PrimaryProxy.Provider, "ReShade Addon") {
		return true
	}
	for _, f := range plan.ChainedFiles {
		if strings.EqualFold(f.Provider, "ReShade Addon") || f.Role == "addon" {
			return true
		}
	}
	return false
}

func collectPlannedDLLs(plan planner.Plan) []planner.PlannedFile {
	if plan.PrimaryProxy.Filename == "" {
		return nil
	}
	out := make([]planner.PlannedFile, 0, 1+len(plan.ChainedFiles))
	out = append(out, plan.PrimaryProxy)
	out = append(out, plan.ChainedFiles...)
	return out
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
