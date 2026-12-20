package catalog

import (
	"testing"

	"github.com/phergul/solas/internal/inspect"
)

func TestParseLumaReleasesAndMatch(t *testing.T) {
	raw := []byte(`[
		{
			"tag_name": "v2.0",
			"draft": false,
			"assets": [
				{"name": "Luma-Prey.zip", "browser_download_url": "https://example.invalid/v2/Luma-Prey.zip", "size": 2048, "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
				{"name": "Luma-BioShock_Series-x32.zip", "browser_download_url": "https://example.invalid/v2/Luma-BioShock_Series-x32.zip", "size": 1024},
				{"name": "Luma-Unity_Engine.zip", "browser_download_url": "https://example.invalid/v2/Luma-Unity_Engine.zip", "size": 1024},
				{"name": "Luma-Debug-PDB.zip", "browser_download_url": "https://example.invalid/v2/pdb.zip"}
			]
		},
		{
			"tag_name": "v1.0",
			"draft": false,
			"assets": [
				{"name": "Luma-Prey.zip", "browser_download_url": "https://example.invalid/v1/Luma-Prey.zip", "size": 1000}
			]
		},
		{
			"tag_name": "v3.0-draft",
			"draft": true,
			"assets": [
				{"name": "Luma-Prey.zip", "browser_download_url": "https://example.invalid/v3/Luma-Prey.zip"}
			]
		}
	]`)

	assets, err := ParseLumaReleasesJSON(raw)
	if err != nil {
		t.Fatalf("ParseLumaReleasesJSON failed: %v", err)
	}
	if len(assets) != 3 {
		t.Fatalf("expected 3 non-debug/non-draft assets, got %d: %+v", len(assets), assets)
	}

	idx := Index{Luma: assets}

	prey, ok := idx.ResolveLumaAsset("luma-prey.zip")
	if !ok {
		t.Fatalf("ResolveLumaAsset(luma-prey.zip) not found")
	}
	if prey.DownloadURL != "https://example.invalid/v2/Luma-Prey.zip" || prey.ReleaseTag != "v2.0" {
		t.Fatalf("expected newest release v2.0 to win, got %+v", prey)
	}
	if prey.SHA256 != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("expected parsed sha256 digest, got %q", prey.SHA256)
	}

	match := idx.MatchLumaGame("480490", "Prey", "/games/Prey", inspect.Analysis{Arch: inspect.ArchX64})
	if match == nil || match.AssetName != "Luma-Prey.zip" || match.MatchKind != "exact" {
		t.Fatalf("MatchLumaGame(Prey) = %+v, want Luma-Prey.zip exact match", match)
	}

	// x32 asset must not match x64 game.
	bioX64 := idx.MatchLumaGame("7670", "BioShock Series", "/games/BioShock", inspect.Analysis{Arch: inspect.ArchX64})
	if bioX64 != nil {
		t.Fatalf("expected x32 Luma asset not to match x64 game, got %+v", bioX64)
	}
	bioX86 := idx.MatchLumaGame("7670", "BioShock Series", "/games/BioShock", inspect.Analysis{Arch: inspect.ArchX86})
	if bioX86 == nil || bioX86.AssetName != "Luma-BioShock_Series-x32.zip" {
		t.Fatalf("expected x32 Luma asset to match x86 game, got %+v", bioX86)
	}

	// Generic Unity Engine fallback.
	unity := idx.MatchLumaGame("99999", "Unknown Indie Game", "/games/Indie", inspect.Analysis{Arch: inspect.ArchX64, Engine: inspect.EngineUnity})
	if unity == nil || !unity.Generic || unity.AssetName != "Luma-Unity_Engine.zip" {
		t.Fatalf("expected generic Unity Luma match, got %+v", unity)
	}
}

func TestScoreSpecialKAsset(t *testing.T) {
	if scoreSpecialKAsset("SpecialK.7z") <= scoreSpecialKAsset("SpecialK.zip") {
		t.Errorf("expected .7z to score higher than .zip")
	}
	if scoreSpecialKAsset("SpecialK.7z") <= scoreSpecialKAsset("SKIF.7z") {
		t.Errorf("expected SpecialK.7z to score higher than SKIF.7z")
	}
	if scoreSpecialKAsset("SpecialK.7z") <= scoreSpecialKAsset("SpecialK_PDB.7z") {
		t.Errorf("expected SpecialK.7z to score higher than SpecialK_PDB.7z")
	}
}
