package apply

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type stubCustomProvider struct {
	id          string
	displayName string
	version     string
	resolveFn   func(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error)
}

func (s *stubCustomProvider) ID() string          { return s.id }
func (s *stubCustomProvider) DisplayName() string { return s.displayName }
func (s *stubCustomProvider) VersionKey(_ ResolveContext) string {
	return s.version
}
func (s *stubCustomProvider) Resolve(ctx context.Context, rctx ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
	return s.resolveFn(ctx, rctx, files)
}

func TestCustomProviderMultiFileDynamicINIInlineMarkerAndVersionedPending(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	srcDir := filepath.Join(tmp, "src")
	for _, d := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	skDLLBytes := []byte("SPECIALK-64-BYTES")
	skSrc := filepath.Join(srcDir, "SpecialK64.dll")
	if err := os.WriteFile(skSrc, skDLLBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	shaderBytes := []byte("float4 PS() : SV_Target { return 1; }")
	shaderSrc := filepath.Join(srcDir, "hdr.hlsl")
	if err := os.WriteFile(shaderSrc, shaderBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Custom "specialk" provider emitting proxy DLL, dynamic <proxy_stem>.ini, inline marker file,
	// and a nested subpath asset, with zero hardcoded switches in Manager.Apply.
	skProv := &stubCustomProvider{
		id:          "specialk",
		displayName: "Special K",
		version:     "25.1.0",
		resolveFn: func(_ context.Context, _ ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
			proxy := files[0].Filename
			iniName := strings.TrimSuffix(proxy, filepath.Ext(proxy)) + ".ini"
			return []ResolvedFile{
				{
					RelPath:  proxy,
					SrcPath:  skSrc,
					Provider: "specialk",
					Role:     planner.RolePrimaryProxy,
				},
				{
					RelPath:  "PlugIns/Luma/hdr.hlsl",
					SrcPath:  shaderSrc,
					Provider: "specialk",
					Role:     "asset",
				},
				{
					RelPath:  "SpecialK.marker",
					Content:  []byte("enabled=1\n"),
					Provider: "specialk",
					Role:     "marker",
				},
				{
					RelPath:  iniName,
					Provider: "specialk",
					Role:     "ini",
					Mutable:  true,
					Config: &ConfigPatch{
						Format: ConfigINI,
						Settings: []INISetting{
							{Section: "Plugin.System", Key: "LoadPlugins", Value: "true"},
						},
					},
				},
			}, nil
		},
	}

	reg := NewRegistry(skProv)
	mgr := NewManager(backupsDir, "", reg)

	plan := planner.Plan{
		Arch: inspect.ArchX64,
		PrimaryProxy: planner.PlannedFile{
			Filename:   "d3d11.dll",
			ProviderID: "specialk",
			Provider:   "Special K",
			Role:       planner.RolePrimaryProxy,
		},
	}

	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "7000",
		GameName:  "Custom Provider Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("Apply with custom provider failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected Changed=true")
	}

	gotDLL, err := os.ReadFile(filepath.Join(gameDir, "d3d11.dll"))
	if err != nil || !bytes.Equal(gotDLL, skDLLBytes) {
		t.Errorf("d3d11.dll mismatch: err=%v", err)
	}
	gotShader, err := os.ReadFile(filepath.Join(gameDir, "PlugIns", "Luma", "hdr.hlsl"))
	if err != nil || !bytes.Equal(gotShader, shaderBytes) {
		t.Errorf("PlugIns/Luma/hdr.hlsl mismatch: err=%v", err)
	}
	gotMarker, err := os.ReadFile(filepath.Join(gameDir, "SpecialK.marker"))
	if err != nil || string(gotMarker) != "enabled=1\n" {
		t.Errorf("SpecialK.marker = (%q, %v)", gotMarker, err)
	}
	gotINI, err := os.ReadFile(filepath.Join(gameDir, "d3d11.ini"))
	if err != nil || !strings.Contains(string(gotINI), "LoadPlugins=true") {
		t.Errorf("d3d11.ini = (%q, %v)", gotINI, err)
	}

	// Re-apply must be idempotent for copied, inline, and config files alike.
	res2, err := mgr.Apply(t.Context(), Request{
		AppID:     "7000",
		GameName:  "Custom Provider Game",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("idempotent re-Apply failed: %v", err)
	}
	if res2.Changed {
		t.Errorf("expected idempotent re-Apply Changed=false")
	}

	// Verify manifest records lowercase provider IDs and versioned ApplySignature.
	st, err := mgr.Status("7000")
	if err != nil || !st.Applied || st.IsDrifted() {
		t.Fatalf("Status = (%+v, %v), want clean applied state", st, err)
	}
	for _, f := range st.Manifest.Files {
		if f.Provider != "specialk" {
			t.Errorf("ManifestFile %s Provider = %q, want specialk", f.RelPath, f.Provider)
		}
	}
	if plan.HasPendingChanges(true, st.Manifest.ApplySignature, st.Manifest.PlanSummary, map[string]string{"specialk": "25.1.0"}) {
		t.Errorf("expected HasPendingChanges=false when version matches")
	}
	if !plan.HasPendingChanges(true, st.Manifest.ApplySignature, st.Manifest.PlanSummary, map[string]string{"specialk": "25.2.0"}) {
		t.Errorf("expected HasPendingChanges=true when version changes")
	}

	// Restore removes all files and prunes PlugIns/Luma and PlugIns.
	if _, err := mgr.Restore("7000"); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, rel := range []string{"d3d11.dll", "d3d11.ini", "SpecialK.marker", "PlugIns"} {
		if _, statErr := os.Stat(filepath.Join(gameDir, rel)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected %s removed after restore, stat err=%v", rel, statErr)
		}
	}
}

func TestApplyNonProxyFileModLifecycle(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game")
	backupsDir := filepath.Join(tmp, "backups")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}

	assetProv := &stubCustomProvider{
		id:          "luma",
		displayName: "Luma",
		resolveFn: func(_ context.Context, _ ResolveContext, files []planner.PlannedFile) ([]ResolvedFile, error) {
			out := make([]ResolvedFile, len(files))
			for i, f := range files {
				out[i] = ResolvedFile{
					RelPath:  f.Filename,
					Content:  []byte("luma-asset-" + f.Filename),
					Provider: "luma",
					Role:     f.Role,
				}
			}
			return out, nil
		},
	}

	mgr := NewManager(backupsDir, "", NewRegistry(assetProv))
	plan := planner.Plan{
		Arch: inspect.ArchX64,
		// No PrimaryProxy: only non-proxy file entries.
		ChainedFiles: []planner.PlannedFile{
			{Filename: "Luma/Shaders/tonemap.hlsl", ProviderID: "luma", Provider: "Luma", Role: "asset"},
		},
	}

	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "7001",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("non-proxy Apply failed: %v", err)
	}
	if !res.Changed || len(res.DeployedFiles) != 1 || res.DeployedFiles[0] != "Luma/Shaders/tonemap.hlsl" {
		t.Fatalf("unexpected ApplyResult: %+v", res)
	}

	// Clearing plan restores cleanly.
	empty := planner.Build(config.DefaultGameConfig("7001"), inspect.Analysis{Arch: inspect.ArchX64})
	clearRes, err := mgr.Apply(t.Context(), Request{
		AppID:     "7001",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      empty,
	})
	if err != nil || !clearRes.Restored {
		t.Fatalf("clearing non-proxy plan = (%+v, %v), want Restored=true", clearRes, err)
	}
	if _, statErr := os.Stat(filepath.Join(gameDir, "Luma")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected empty Luma dir pruned after clear, err=%v", statErr)
	}
}
