package apply

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

func setupDriftTestManager(t *testing.T) (root, gameDir, backupsDir string, mgr *Manager, plan planner.Plan, analysis inspect.Analysis, reshadeBytes, compBytes []byte) {
	t.Helper()

	root = t.TempDir()
	gameDir = filepath.Join(root, "game")
	backupsDir = filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}

	reshadeBytes = buildTestPE(true, "reshade-64-drift")
	compBytes = buildTestPE(true, "d3dcompiler-47-drift")
	srcReShade := filepath.Join(root, "ReShade64.dll")
	srcComp := filepath.Join(root, "d3dcompiler_47.dll")
	if err := os.WriteFile(srcReShade, reshadeBytes, 0o644); err != nil {
		t.Fatalf("write src reshade: %v", err)
	}
	if err := os.WriteFile(srcComp, compBytes, 0o644); err != nil {
		t.Fatalf("write src comp: %v", err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"reshade":            srcReShade,
			"d3dcompiler_47.dll": srcComp,
		},
	})
	mgr = NewManager(backupsDir, shadersDir, registry)

	analysis = inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods.ReShade = config.ReShadeStandard
	plan = planner.Build(cfg, analysis)
	return
}

func TestDriftDetectionLifecycle(t *testing.T) {
	_, gameDir, _, mgr, plan, analysis, reshadeBytes, _ := setupDriftTestManager(t)

	// Pre-existing game dxgi.dll v1.0.
	origV1 := []byte("GAME-ORIGINAL-DXGI-V1")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origV1, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// 1. Clean state reports no drift.
	st, err := mgr.Status("1091500")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !st.Applied || st.IsDrifted() {
		t.Fatalf("Status after clean apply = %+v, want Applied=true, Drifted=false", st)
	}

	// 2. Runtime INI customization by ReShade/user must NOT trigger false-positive drift.
	iniPath := filepath.Join(gameDir, "ReShade.ini")
	rawINI, err := os.ReadFile(iniPath)
	if err != nil {
		t.Fatalf("read ReShade.ini: %v", err)
	}
	if err := os.WriteFile(iniPath, append(rawINI, []byte("\nCurrentPresetPath=.\\MyPreset.ini\n")...), 0o644); err != nil {
		t.Fatalf("update ReShade.ini: %v", err)
	}
	st, err = mgr.Status("1091500")
	if err != nil {
		t.Fatalf("Status after INI edit failed: %v", err)
	}
	if st.IsDrifted() {
		t.Fatalf("in-game ReShade.ini modification must not be flagged as drift: %+v", st.Drift)
	}

	// 3. Deleting ReShade.ini DOES trigger DriftMissing.
	if err := os.Remove(iniPath); err != nil {
		t.Fatalf("remove ReShade.ini: %v", err)
	}
	st, err = mgr.Status("1091500")
	if err != nil {
		t.Fatalf("Status after INI remove failed: %v", err)
	}
	if !st.IsDrifted() || st.Drift.Summary() != "Missing: ReShade.ini" {
		t.Fatalf("expected Missing: ReShade.ini drift, got %+v", st.Drift)
	}

	// 4. Simulate Steam update: overwrites dxgi.dll with v2.0 and deletes d3dcompiler_47.dll.
	steamV2 := []byte("STEAM-UPDATED-DXGI-V2")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), steamV2, 0o644); err != nil {
		t.Fatalf("write steam v2 dxgi.dll: %v", err)
	}
	if err := os.Remove(filepath.Join(gameDir, "d3dcompiler_47.dll")); err != nil {
		t.Fatalf("remove d3dcompiler_47.dll: %v", err)
	}

	st, err = mgr.Status("1091500")
	if err != nil {
		t.Fatalf("Status after Steam update failed: %v", err)
	}
	if !st.IsDrifted() {
		t.Fatalf("expected drift after Steam update, got %+v", st)
	}
	wantSummary := "Missing: d3dcompiler_47.dll, ReShade.ini; Modified: dxgi.dll"
	if got := st.Drift.Summary(); got != wantSummary {
		t.Errorf("Drift.Summary() = %q, want %q", got, wantSummary)
	}
	if len(st.Drift.Files) != 3 {
		t.Fatalf("expected 3 drifted files, got %+v", st.Drift.Files)
	}
	if st.Drift.Files[0].RelPath != "dxgi.dll" || st.Drift.Files[0].Kind != DriftModified || st.Drift.Files[0].ActualSHA256 != shaHex(steamV2) {
		t.Errorf("unexpected drifted dxgi.dll entry: %+v", st.Drift.Files[0])
	}

	// 5. Re-apply repairs all drifted files and refreshes the backup to Steam's v2.0 dxgi.dll.
	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("re-Apply after drift failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected re-Apply after drift to report Changed=true")
	}

	gotDXGI, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil || !bytes.Equal(gotDXGI, reshadeBytes) {
		t.Errorf("dxgi.dll not re-deployed after drift (err=%v)", err)
	}
	st, err = mgr.Status("1091500")
	if err != nil || !st.Applied || st.IsDrifted() {
		t.Fatalf("Status after re-Apply = (%+v, %v), want Applied=true, Drifted=false", st, err)
	}

	// 6. Restoring after a Steam-updated re-apply must restore Steam's v2.0 dxgi.dll, not stale v1.0.
	if _, err := mgr.Restore("1091500"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredDXGI, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil {
		t.Fatalf("read restored dxgi.dll: %v", err)
	}
	if !bytes.Equal(restoredDXGI, steamV2) {
		t.Errorf("restored dxgi.dll = %q, want updated Steam v2 %q", string(restoredDXGI), string(steamV2))
	}
}

func TestDriftReApplyPreservesNewlyShippedSteamFile(t *testing.T) {
	_, gameDir, _, mgr, plan, analysis, _, _ := setupDriftTestManager(t)

	// Fresh game directory with NO pre-existing dxgi.dll (ActionCreated).
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Steam update later ships a real dxgi.dll in the game directory.
	newSteamDXGI := []byte("NEWLY-SHIPPED-STEAM-DXGI")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), newSteamDXGI, 0o644); err != nil {
		t.Fatalf("write new steam dxgi.dll: %v", err)
	}

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("re-Apply failed: %v", err)
	}

	// Restore must restore the Steam-shipped dxgi.dll rather than deleting it.
	if _, err := mgr.Restore("1091500"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil {
		t.Fatalf("expected newly-shipped Steam dxgi.dll to be restored, err=%v", err)
	}
	if !bytes.Equal(got, newSteamDXGI) {
		t.Errorf("restored dxgi.dll = %q, want %q", string(got), string(newSteamDXGI))
	}
}

func TestDriftTargetDirMissingAndCheckAllStatus(t *testing.T) {
	root, gameDir, backupsDir, mgr, plan, analysis, _, _ := setupDriftTestManager(t)

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("Apply 1091500 failed: %v", err)
	}

	// Second applied game that stays clean.
	gameDir2 := filepath.Join(root, "game2")
	if err := os.MkdirAll(gameDir2, 0o755); err != nil {
		t.Fatalf("mkdir gameDir2: %v", err)
	}
	analysis2 := analysis
	analysis2.TargetDir = gameDir2
	cfg2 := config.DefaultGameConfig("292030")
	cfg2.Mods.ReShade = config.ReShadeStandard
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "292030",
		GameName:  "The Witcher 3",
		TargetDir: gameDir2,
		Arch:      inspect.ArchX64,
		Analysis:  analysis2,
		Plan:      planner.Build(cfg2, analysis2),
	}); err != nil {
		t.Fatalf("Apply 292030 failed: %v", err)
	}

	// Remove gameDir for 1091500 to simulate uninstalled/moved game.
	if err := os.RemoveAll(gameDir); err != nil {
		t.Fatalf("remove gameDir: %v", err)
	}

	backupMgr := NewManager(backupsDir, "", nil)
	states := backupMgr.CheckAllStatus(t.Context(), []string{"999999", "292030", "1091500"})
	if len(states) != 3 {
		t.Fatalf("len(states) = %d, want 3", len(states))
	}
	if states[0].Applied || states[0].IsDrifted() {
		t.Errorf("unapplied app 999999 state = %+v", states[0])
	}
	if !states[1].Applied || states[1].IsDrifted() {
		t.Errorf("clean app 292030 state = %+v", states[1])
	}
	if !states[2].Applied || !states[2].IsDrifted() || !states[2].Drift.TargetDirMissing {
		t.Errorf("missing-dir app 1091500 state = %+v", states[2])
	}
	if got := states[2].Drift.Summary(); got != "Target directory missing" {
		t.Errorf("Summary() = %q, want %q", got, "Target directory missing")
	}
}

func TestDriftReApplyFailurePreservesOriginalBackupBeforeCommit(t *testing.T) {
	_, gameDir, backupsDir, mgr, plan, analysis, _, _ := setupDriftTestManager(t)

	origV1 := []byte("GAME-ORIGINAL-DXGI-V1")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origV1, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("initial Apply failed: %v", err)
	}

	prevManifest, err := LoadManifest(backupsDir, "1091500")
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	var prevDXGI ManifestFile
	for _, f := range prevManifest.Files {
		if f.RelPath == "dxgi.dll" {
			prevDXGI = f
			break
		}
	}
	if prevDXGI.BackupFile == "" || prevDXGI.OriginalSHA256 != shaHex(origV1) {
		t.Fatalf("unexpected initial dxgi.dll manifest entry: %+v", prevDXGI)
	}
	origBackupPath := filepath.Join(backupsDir, "1091500", "files", prevDXGI.BackupFile)

	// Drift dxgi.dll to Steam v2, and replace d3dcompiler_47.dll (staged after dxgi.dll)
	// with a directory so staging fails AFTER refreshDriftedBackup and BEFORE manifest commit.
	steamV2 := []byte("STEAM-UPDATED-DXGI-V2")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), steamV2, 0o644); err != nil {
		t.Fatalf("write steam v2 dxgi.dll: %v", err)
	}
	compPath := filepath.Join(gameDir, "d3dcompiler_47.dll")
	if err := os.Remove(compPath); err != nil {
		t.Fatalf("remove d3dcompiler_47.dll: %v", err)
	}
	if err := os.Mkdir(compPath, 0o755); err != nil {
		t.Fatalf("mkdir d3dcompiler_47.dll blocker: %v", err)
	}

	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err == nil {
		t.Fatalf("expected re-Apply to fail when d3dcompiler_47.dll is a directory")
	}

	// Original backup file must still be intact on disk and match prev.OriginalSHA256.
	gotBackup, err := os.ReadFile(origBackupPath)
	if err != nil {
		t.Fatalf("read original backup after failed re-Apply: %v", err)
	}
	if !bytes.Equal(gotBackup, origV1) || shaHex(gotBackup) != prevDXGI.OriginalSHA256 {
		t.Fatalf("original backup was clobbered before commit: got sha %s want %s", shaHex(gotBackup), prevDXGI.OriginalSHA256)
	}

	// Temporary refreshed backup file must have been cleaned up on failure.
	entries, err := os.ReadDir(filepath.Join(backupsDir, "1091500", "files"))
	if err != nil {
		t.Fatalf("readdir backup files: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != prevDXGI.BackupFile {
		t.Fatalf("unexpected backup files remaining after aborted re-Apply: %v", entries)
	}

	// Clear the obstacle and re-apply; superseded old backup must be removed after final commit.
	if err := os.Remove(compPath); err != nil {
		t.Fatalf("remove blocker dir: %v", err)
	}
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "1091500",
		GameName:  "Cyberpunk 2077",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	}); err != nil {
		t.Fatalf("re-Apply after clearing blocker failed: %v", err)
	}

	updatedManifest, err := LoadManifest(backupsDir, "1091500")
	if err != nil {
		t.Fatalf("LoadManifest after re-Apply failed: %v", err)
	}
	var newDXGI ManifestFile
	for _, f := range updatedManifest.Files {
		if f.RelPath == "dxgi.dll" {
			newDXGI = f
			break
		}
	}
	if newDXGI.BackupFile == "" || newDXGI.BackupFile == prevDXGI.BackupFile {
		t.Fatalf("expected new unique backup filename after drift refresh, got %q (prev %q)", newDXGI.BackupFile, prevDXGI.BackupFile)
	}
	if _, err := os.Stat(origBackupPath); !os.IsNotExist(err) {
		t.Fatalf("expected superseded backup %s to be deleted after final commit, stat err=%v", origBackupPath, err)
	}

	if _, err := mgr.Restore("1091500"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredDXGI, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil || !bytes.Equal(restoredDXGI, steamV2) {
		t.Fatalf("Restore recovered %q (err=%v), want %q", string(restoredDXGI), err, string(steamV2))
	}
}

func TestPrefixMovePreservesPreviousUserRegBackupBeforeCommit(t *testing.T) {
	root, gameDir, backupsDir, mgr, plan, analysis, _, _ := setupDriftTestManager(t)

	prefix1 := filepath.Join(root, "pfx1")
	prefix2 := filepath.Join(root, "pfx2")
	if err := os.MkdirAll(prefix1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(prefix2, 0o755); err != nil {
		t.Fatal(err)
	}

	origReg1 := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"dxgi\"=\"builtin\"\n"
	origReg2 := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\Drivers] 1700000001\n\"Audio\"=\"pulse\"\n"
	reg1Path := filepath.Join(prefix1, "user.reg")
	reg2Path := filepath.Join(prefix2, "user.reg")
	if err := os.WriteFile(reg1Path, []byte(origReg1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reg2Path, []byte(origReg2), 0o644); err != nil {
		t.Fatal(err)
	}

	// Initial apply against prefix1.
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefix1,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	}); err != nil {
		t.Fatalf("initial Apply failed: %v", err)
	}

	prevManifest, err := LoadManifest(backupsDir, "1091500")
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	if prevManifest.UserReg == nil || prevManifest.UserReg.BackupFile != "user.reg.bak" {
		t.Fatalf("unexpected initial UserReg manifest: %+v", prevManifest.UserReg)
	}
	backupDir := filepath.Join(backupsDir, "1091500")
	origBakPath := filepath.Join(backupDir, prevManifest.UserReg.BackupFile)

	// 1. Simulate failure after prepareUserReg (prefix moved to prefix2) and before transition manifest commit.
	stagedPlan, err := prepareUserReg(prefix2, plan.DLLOverrides, prevManifest, backupDir, time.Unix(1750000000, 0))
	if err != nil {
		t.Fatalf("prepareUserReg failed: %v", err)
	}
	if stagedPlan.createdBackupPath == "" || stagedPlan.createdBackupPath == origBakPath {
		t.Fatalf("expected prefix move to stage a new distinct user.reg backup, got %q (orig %q)", stagedPlan.createdBackupPath, origBakPath)
	}
	if stagedPlan.supersededBackupPath != origBakPath {
		t.Fatalf("supersededBackupPath = %q, want %q", stagedPlan.supersededBackupPath, origBakPath)
	}

	stager := newFileStager(nil, filepath.Join(backupDir, "files"), nil, 0)
	stager.trackBackup(stagedPlan.createdBackupPath)
	stager.trackSupersededBackup(stagedPlan.supersededBackupPath)
	stager.cleanup(backupDir, prevManifest)

	// Previous prefix's user.reg.bak must remain intact and new staged backup must be removed.
	gotOrigBak, err := os.ReadFile(origBakPath)
	if err != nil {
		t.Fatalf("read original user.reg.bak after aborted prefix move: %v", err)
	}
	if string(gotOrigBak) != origReg1 {
		t.Fatalf("original user.reg.bak was overwritten before commit:\ngot:\n%s\nwant:\n%s", string(gotOrigBak), origReg1)
	}
	if _, err := os.Stat(stagedPlan.createdBackupPath); !os.IsNotExist(err) {
		t.Fatalf("expected aborted staged user.reg backup %s to be cleaned up, err=%v", stagedPlan.createdBackupPath, err)
	}

	// 2. Full Manager.Apply after prefix move commits the new backup, reverts prefix1, patches prefix2,
	// removes superseded user.reg.bak, and Restore cleanly restores prefix2.
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefix2,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	}); err != nil {
		t.Fatalf("Apply after prefix move failed: %v", err)
	}

	movedManifest, err := LoadManifest(backupsDir, "1091500")
	if err != nil {
		t.Fatalf("LoadManifest after prefix move failed: %v", err)
	}
	if movedManifest.UserReg == nil || movedManifest.UserReg.Path != reg2Path {
		t.Fatalf("unexpected moved UserReg manifest: %+v", movedManifest.UserReg)
	}
	if movedManifest.UserReg.BackupFile == "" || movedManifest.UserReg.BackupFile == "user.reg.bak" {
		t.Fatalf("expected new unique user.reg backup filename after prefix move, got %q", movedManifest.UserReg.BackupFile)
	}
	if _, err := os.Stat(origBakPath); !os.IsNotExist(err) {
		t.Fatalf("expected superseded user.reg.bak to be deleted after final commit, err=%v", err)
	}
	newBakBytes, err := os.ReadFile(filepath.Join(backupDir, movedManifest.UserReg.BackupFile))
	if err != nil || string(newBakBytes) != origReg2 {
		t.Fatalf("new user.reg backup mismatch (err=%v): got %q", err, string(newBakBytes))
	}

	// Old prefix user.reg should be reverted to original builtin override.
	reg1After, err := os.ReadFile(reg1Path)
	if err != nil || !strings.Contains(string(reg1After), `"dxgi"="builtin"`) {
		t.Fatalf("prefix1 user.reg was not reverted after prefix move (err=%v):\n%s", err, string(reg1After))
	}

	// Restore should revert prefix2 user.reg and remove backupDir cleanly.
	if _, err := mgr.Restore("1091500"); err != nil {
		t.Fatalf("Restore after prefix move failed: %v", err)
	}
	reg2After, err := os.ReadFile(reg2Path)
	if err != nil {
		t.Fatalf("read prefix2 user.reg after restore: %v", err)
	}
	if strings.Contains(string(reg2After), `"dxgi"`) {
		t.Fatalf("prefix2 user.reg still contains dxgi override after restore:\n%s", string(reg2After))
	}
}
