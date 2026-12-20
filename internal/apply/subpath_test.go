package apply

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

func TestSubpathDeployDriftObsoleteCleanupAndRestore(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	shadersDir := filepath.Join(tmp, "shaders")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-existing files with the SAME basename at root and in a nested subpath,
	// plus an unrelated user file inside a shared directory that Solas will also deploy into.
	origRootDXGI := []byte("ORIGINAL-ROOT-DXGI")
	origSubDXGI := []byte("ORIGINAL-PLUGINS-DXGI")
	userNotes := []byte("keep-my-notes")

	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origRootDXGI, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gameDir, "PlugIns"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "PlugIns", "dxgi.dll"), origSubDXGI, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gameDir, "Luma"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "Luma", "user_notes.txt"), userNotes, 0o644); err != nil {
		t.Fatal(err)
	}

	modRootBytes := []byte("MOD-ROOT-DXGI")
	modSubDXGIBytes := []byte("MOD-SUB-DXGI")
	modReShadeBytes := []byte("MOD-SUB-RESHADE")
	modShaderBytes := []byte("float4 main() : SV_Target { return 1; }")

	writeSrc := func(name string, data []byte) string {
		p := filepath.Join(srcDir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	srcRoot := writeSrc("root.dll", modRootBytes)
	srcSubDXGI := writeSrc("sub_dxgi.dll", modSubDXGIBytes)
	srcReShade := writeSrc("reshade.dll", modReShadeBytes)
	srcShader := writeSrc("hdr.hlsl", modShaderBytes)

	registry := NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"dxgi.dll":                                 srcRoot,
			"PlugIns/dxgi.dll":                         srcSubDXGI,
			"PlugIns/ThirdParty/ReShade/ReShade64.dll": srcReShade,
			"Luma/Shaders/hdr.hlsl":                    srcShader,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	plan1 := planner.Plan{
		PrimaryProxy: planner.PlannedFile{
			Filename: "dxgi.dll",
			Provider: planner.ProviderReShade,
			Role:     planner.RolePrimaryProxy,
		},
		ChainedFiles: []planner.PlannedFile{
			{Filename: "PlugIns/dxgi.dll", Provider: planner.ProviderReShade, Role: planner.RoleChained},
			{Filename: "PlugIns/ThirdParty/ReShade/ReShade64.dll", Provider: planner.ProviderReShade, Role: planner.RoleChained},
			{Filename: "Luma/Shaders/hdr.hlsl", Provider: planner.ProviderRenoDX, Role: "asset"},
		},
		INIEdits: []planner.INIEdit{
			{File: "ReShade.ini", Summary: "Configure shared shader paths"},
		},
	}

	res1, err := mgr.Apply(t.Context(), Request{
		AppID:     "5000",
		GameName:  "Subpath Test Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan1,
	})
	if err != nil {
		t.Fatalf("initial subpath Apply failed: %v", err)
	}
	if !res1.Changed {
		t.Fatalf("expected res1.Changed=true")
	}

	// Verify deployed bytes at all paths (including same-basename root vs subpath).
	checkBytes := func(rel string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	checkBytes("dxgi.dll", modRootBytes)
	checkBytes("PlugIns/dxgi.dll", modSubDXGIBytes)
	checkBytes("PlugIns/ThirdParty/ReShade/ReShade64.dll", modReShadeBytes)
	checkBytes("Luma/Shaders/hdr.hlsl", modShaderBytes)

	// Verify manifest v2 schema, flat collision-free backup names, and Mutable flags.
	manifest, err := LoadManifest(backupsDir, "5000")
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if manifest.Version != ManifestVersion {
		t.Errorf("manifest.Version = %d, want %d", manifest.Version, ManifestVersion)
	}
	byRel := make(map[string]ManifestFile, len(manifest.Files))
	for _, f := range manifest.Files {
		byRel[f.RelPath] = f
	}
	if byRel["dxgi.dll"].BackupFile != "dxgi.dll" {
		t.Errorf("root dxgi.dll BackupFile = %q, want dxgi.dll", byRel["dxgi.dll"].BackupFile)
	}
	subBackup := byRel["PlugIns/dxgi.dll"].BackupFile
	if subBackup == "" || subBackup == "dxgi.dll" || strings.Contains(subBackup, "/") {
		t.Errorf("nested PlugIns/dxgi.dll BackupFile = %q, want flat collision-free name", subBackup)
	}
	if !byRel["ReShade.ini"].Mutable {
		t.Errorf("expected ReShade.ini Mutable=true")
	}
	if byRel["Luma/Shaders/hdr.hlsl"].Mutable {
		t.Errorf("expected Luma/Shaders/hdr.hlsl Mutable=false")
	}

	// Re-apply identical plan must be idempotent (Changed == false).
	resIdem, err := mgr.Apply(t.Context(), Request{
		AppID:     "5000",
		GameName:  "Subpath Test Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan1,
	})
	if err != nil {
		t.Fatalf("idempotent Apply failed: %v", err)
	}
	if resIdem.Changed {
		t.Errorf("expected idempotent re-Apply Changed=false")
	}

	// Drift detection on nested immutable asset + missing nested DLL.
	if err := os.WriteFile(filepath.Join(gameDir, "Luma", "Shaders", "hdr.hlsl"), []byte("TAMPERED"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(gameDir, "PlugIns", "ThirdParty", "ReShade", "ReShade64.dll")); err != nil {
		t.Fatal(err)
	}
	st, err := mgr.Status("5000")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !st.IsDrifted() {
		t.Fatalf("expected drift for modified shader and missing nested DLL")
	}
	wantDrift := "Missing: PlugIns/ThirdParty/ReShade/ReShade64.dll; Modified: Luma/Shaders/hdr.hlsl"
	if got := st.Drift.Summary(); got != wantDrift {
		t.Errorf("Drift.Summary() = %q, want %q", got, wantDrift)
	}
	// Restore clean shader bytes before plan2 so Luma/Shaders/hdr.hlsl stays ActionCreated
	// (otherwise re-apply treats the modified file as a Steam update and backs it up).
	if err := os.WriteFile(filepath.Join(gameDir, "Luma", "Shaders", "hdr.hlsl"), modShaderBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Re-apply a reduced plan that drops both PlugIns/* entries, keeping root dxgi.dll + Luma/Shaders/hdr.hlsl.
	plan2 := planner.Plan{
		PrimaryProxy: planner.PlannedFile{
			Filename: "dxgi.dll",
			Provider: planner.ProviderReShade,
			Role:     planner.RolePrimaryProxy,
		},
		ChainedFiles: []planner.PlannedFile{
			{Filename: "Luma/Shaders/hdr.hlsl", Provider: planner.ProviderRenoDX, Role: "asset"},
		},
		INIEdits: []planner.INIEdit{
			{File: "ReShade.ini", Summary: "Configure shared shader paths"},
		},
	}
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "5000",
		GameName:  "Subpath Test Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan2,
	}); err != nil {
		t.Fatalf("reduced re-Apply failed: %v", err)
	}

	// PlugIns/dxgi.dll must be restored to its original bytes, so PlugIns/ remains,
	// while empty PlugIns/ThirdParty/ReShade and PlugIns/ThirdParty must be pruned.
	checkBytes("PlugIns/dxgi.dll", origSubDXGI)
	if _, err := os.Stat(filepath.Join(gameDir, "PlugIns", "ThirdParty")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected empty obsolete PlugIns/ThirdParty dir to be pruned, stat err=%v", err)
	}

	// Full Restore: restores root dxgi.dll, removes Luma/Shaders/hdr.hlsl and prunes empty Luma/Shaders,
	// while preserving Luma/user_notes.txt and PlugIns/dxgi.dll.
	if _, err := mgr.Restore("5000"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	checkBytes("dxgi.dll", origRootDXGI)
	checkBytes("PlugIns/dxgi.dll", origSubDXGI)
	checkBytes("Luma/user_notes.txt", userNotes)
	if _, err := os.Stat(filepath.Join(gameDir, "Luma", "Shaders")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected empty Luma/Shaders dir to be pruned after restore, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "ReShade.ini")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected ReShade.ini removed after restore, stat err=%v", err)
	}
}

func TestSubpathMutableFlagCustomFileDrift(t *testing.T) {
	gameDir := t.TempDir()
	cfgPath := filepath.Join(gameDir, "Luma", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := []byte(`{"brightness":1.0}`)
	if err := os.WriteFile(cfgPath, initial, 0o644); err != nil {
		t.Fatal(err)
	}

	m := &Manifest{
		Version:   ManifestVersion,
		AppID:     "5001",
		TargetDir: gameDir,
		Files: []ManifestFile{
			{
				RelPath:       "Luma/config.json",
				Action:        ActionCreated,
				Provider:      "luma",
				Role:          "config",
				Mutable:       true,
				AppliedSHA256: shaHex(initial),
			},
		},
	}

	// Runtime edit to a Mutable=true non-INI config must not trigger drift.
	if err := os.WriteFile(cfgPath, []byte(`{"brightness":1.5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := CheckDrift(m)
	if err != nil {
		t.Fatalf("CheckDrift failed: %v", err)
	}
	if rep.Drifted {
		t.Fatalf("expected Mutable=true config edit not to drift, got %+v", rep)
	}

	// Deleting it must still report DriftMissing.
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	rep, err = CheckDrift(m)
	if err != nil {
		t.Fatalf("CheckDrift after delete failed: %v", err)
	}
	if !rep.Drifted || rep.Summary() != "Missing: Luma/config.json" {
		t.Fatalf("expected Missing: Luma/config.json drift, got %+v", rep)
	}
}

func TestSubpathSymlinkEscapeRejected(t *testing.T) {
	t.Run("intermediate directory symlink", func(t *testing.T) {
		tmp := t.TempDir()
		gameDir := filepath.Join(tmp, "game")
		outsideDir := filepath.Join(tmp, "outside")
		backupsDir := filepath.Join(tmp, "backups")
		for _, d := range []string{gameDir, outsideDir} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(outsideDir, filepath.Join(gameDir, "PlugIns")); err != nil {
			t.Fatal(err)
		}

		modSrc := filepath.Join(tmp, "mod.dll")
		if err := os.WriteFile(modSrc, []byte("MOD"), 0o644); err != nil {
			t.Fatal(err)
		}
		mgr := NewManager(backupsDir, "", NewDefaultRegistry(RegistryOptions{
			LocalOverrides: map[string]string{
				"dxgi.dll":            modSrc,
				"PlugIns/escaped.dll": modSrc,
			},
		}))
		_, err := mgr.Apply(t.Context(), Request{
			AppID:     "5002",
			TargetDir: gameDir,
			Arch:      inspect.ArchX64,
			Plan: planner.Plan{
				PrimaryProxy: planner.PlannedFile{Filename: "dxgi.dll", Provider: planner.ProviderReShade, Role: planner.RolePrimaryProxy},
				ChainedFiles: []planner.PlannedFile{{Filename: "PlugIns/escaped.dll", Provider: planner.ProviderReShade, Role: planner.RoleChained}},
			},
		})
		if err == nil {
			t.Fatalf("expected Apply to reject symlinked intermediate directory escaping TargetDir")
		}
		if _, statErr := os.Stat(filepath.Join(outsideDir, "escaped.dll")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("file was written outside TargetDir via symlink: stat err=%v", statErr)
		}
	})

	t.Run("external leaf symlink rejected on apply and drift", func(t *testing.T) {
		tmp := t.TempDir()
		gameDir := filepath.Join(tmp, "game")
		outsideSecret := filepath.Join(tmp, "secret.txt")
		backupsDir := filepath.Join(tmp, "backups")
		if err := os.MkdirAll(gameDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outsideSecret, []byte("SECRET"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideSecret, filepath.Join(gameDir, "dxgi.dll")); err != nil {
			t.Fatal(err)
		}

		modSrc := filepath.Join(tmp, "mod.dll")
		if err := os.WriteFile(modSrc, []byte("MOD"), 0o644); err != nil {
			t.Fatal(err)
		}
		mgr := NewManager(backupsDir, "", NewDefaultRegistry(RegistryOptions{
			LocalOverrides: map[string]string{"dxgi.dll": modSrc},
		}))
		_, err := mgr.Apply(t.Context(), Request{
			AppID:     "5003",
			TargetDir: gameDir,
			Arch:      inspect.ArchX64,
			Plan: planner.Plan{
				PrimaryProxy: planner.PlannedFile{Filename: "dxgi.dll", Provider: planner.ProviderReShade, Role: planner.RolePrimaryProxy},
			},
		})
		if err == nil {
			t.Fatalf("expected Apply to reject external leaf symlink")
		}

		// CheckDrift must also reject an external symlink rather than hashing outside TargetDir.
		_, driftErr := CheckDrift(&Manifest{
			Version:   ManifestVersion,
			AppID:     "5003",
			TargetDir: gameDir,
			Files: []ManifestFile{
				{RelPath: "dxgi.dll", Action: ActionCreated, AppliedSHA256: shaHex([]byte("MOD"))},
			},
		})
		if driftErr == nil {
			t.Fatalf("expected CheckDrift to reject external symlink")
		}
	})
}

func TestV1ManifestBackwardCompatibility(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	appFilesDir := filepath.Join(backupsDir, "6000", "files")
	for _, d := range []string{gameDir, appFilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	origDXGI := []byte("V1-ORIGINAL-DXGI")
	appliedDXGI := []byte("V1-APPLIED-DXGI")
	if err := os.WriteFile(filepath.Join(appFilesDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), appliedDXGI, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "ReShade.ini"), []byte("[GENERAL]\nCustom=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rawV1 := `{
  "version": 1,
  "app_id": "6000",
  "game_name": "Legacy V1 Game",
  "target_dir": "` + gameDir + `",
  "files": [
    {
      "rel_path": "dxgi.dll",
      "action": "replaced",
      "provider": "ReShade",
      "role": "primary-proxy",
      "backup_file": "dxgi.dll",
      "original_sha256": "` + shaHex(origDXGI) + `",
      "original_mode": 420,
      "applied_sha256": "` + shaHex(appliedDXGI) + `"
    },
    {
      "rel_path": "ReShade.ini",
      "action": "created",
      "provider": "Solas",
      "role": "ini",
      "applied_sha256": "deadbeef"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(backupsDir, "6000", "manifest.json"), []byte(rawV1), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(backupsDir, "", nil)
	st, err := mgr.Status("6000")
	if err != nil {
		t.Fatalf("Status on v1 manifest failed: %v", err)
	}
	if !st.Applied || st.IsDrifted() {
		t.Fatalf("v1 Status = %+v, want Applied=true, Drifted=false (legacy role=ini should remain mutable)", st)
	}

	res, err := mgr.Restore("6000")
	if err != nil || !res.Restored {
		t.Fatalf("Restore v1 manifest = (%+v, %v), want Restored=true", res, err)
	}
	gotDXGI, err := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if err != nil || !bytes.Equal(gotDXGI, origDXGI) {
		t.Errorf("restored dxgi.dll = (%q, %v), want %q", gotDXGI, err, origDXGI)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "ReShade.ini")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected ReShade.ini removed on v1 restore, err=%v", err)
	}
}

func TestLoadManifestRejectsSubpathTraversalAndBackslashes(t *testing.T) {
	backupsDir := t.TempDir()
	gameDir := t.TempDir()
	appBackupDir := filepath.Join(backupsDir, "6001")
	if err := os.MkdirAll(appBackupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		relPath string
	}{
		{"nested parent traversal", "PlugIns/../../outside.dll"},
		{"absolute path", "/etc/passwd"},
		{"backslash separator", `PlugIns\\ReShade64.dll`},
		{"dot path", "."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"version":2,"app_id":"6001","target_dir":"` + gameDir + `","files":[{"rel_path":"` + tc.relPath + `","action":"created"}]}`
			if err := os.WriteFile(filepath.Join(appBackupDir, "manifest.json"), []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadManifest(backupsDir, "6001"); err == nil {
				t.Fatalf("LoadManifest accepted invalid rel_path %q", tc.relPath)
			}
		})
	}
}
