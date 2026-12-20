package apply

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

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
