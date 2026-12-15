package catalog

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
)

const sampleEffectPackagesINI = "\xef\xbb\xbf" + `; Official ReShade EffectPackages.ini fixture
[1576227060]
PackageName=Standard effects
PackageDescription=Core shaders and headers required by other shader packs
InstallPath=.\reshade-shaders\Shaders
TextureInstallPath=.\reshade-shaders\Textures
DownloadUrl=https://github.com/crosire/reshade-shaders/archive/slim.zip
RepositoryUrl=https://github.com/crosire/reshade-shaders
Required=1
Enabled=1

[2812398123]
PackageName=SweetFX by CeeJay.dk
PackageDescription=Classic post-processing suite (SMAA, Vibrance, LumaSharpen)
InstallPath=.\reshade-shaders\Shaders\SweetFX
TextureInstallPath=.\reshade-shaders\Textures\SweetFX
DownloadUrl=https://github.com/CeeJayDK/SweetFX/archive/master.zip
RepositoryUrl=https://github.com/CeeJayDK/SweetFX
Enabled=1
DenyEffectFiles=ASCII.fx, Cartoon.fx

[lilium_hdr]
PackageName=Lilium's HDR Shaders
PackageDescription=HDR analysis, tone mapping, and black floor fix
InstallPath=.\Shaders\Lilium
TextureInstallPath=.\Textures\Lilium
DownloadUrl=https://github.com/EndlesslyFlowering/ReShade_HDR_shaders/archive/master.zip
RepositoryUrl=https://github.com/EndlesslyFlowering/ReShade_HDR_shaders
EffectFiles=lilium__hdr_analysis.fx, lilium__tone_mapping.fx

[broken_no_url]
PackageName=Missing Download URL
InstallPath=.\Broken

[traversal_attempt]
PackageName=Traversal Test
InstallPath=..\..\evil
TextureInstallPath=/etc/passwd
DownloadUrl=https://example.invalid/test.zip
`

func TestParseEffectPackagesINI(t *testing.T) {
	packs := ParseEffectPackagesINI(sampleEffectPackagesINI)
	if len(packs) != 4 {
		t.Fatalf("expected 4 valid shader packs (skipping missing DownloadUrl), got %d: %+v", len(packs), packs)
	}

	std := packs[0]
	if std.ID != "standard-effects" || std.Name != "Standard effects" {
		t.Fatalf("unexpected standard pack identity: %+v", std)
	}
	if !std.Required || !std.EnabledByDefault {
		t.Fatalf("expected standard pack Required=true and EnabledByDefault=true: %+v", std)
	}
	if std.InstallPath != "" || std.TextureInstallPath != "" {
		t.Fatalf("expected root install paths for standard pack, got shaders=%q textures=%q", std.InstallPath, std.TextureInstallPath)
	}

	sfx := packs[1]
	if sfx.ID != "sweetfx" || sfx.InstallPath != "SweetFX" || sfx.TextureInstallPath != "SweetFX" {
		t.Fatalf("unexpected SweetFX pack: %+v", sfx)
	}
	if !slices.Equal(sfx.DenyEffectFiles, []string{"ASCII.fx", "Cartoon.fx"}) {
		t.Fatalf("unexpected DenyEffectFiles: %+v", sfx.DenyEffectFiles)
	}

	lilium := packs[2]
	if lilium.ID != "lilium-hdr" || lilium.InstallPath != "Lilium" || lilium.TextureInstallPath != "Lilium" {
		t.Fatalf("unexpected Lilium pack: %+v", lilium)
	}
	if !slices.Equal(lilium.EffectFiles, []string{"lilium__hdr_analysis.fx", "lilium__tone_mapping.fx"}) {
		t.Fatalf("unexpected EffectFiles: %+v", lilium.EffectFiles)
	}

	trav := packs[3]
	if trav.InstallPath != "" {
		t.Fatalf("expected traversal InstallPath to normalize to empty root, got %q", trav.InstallPath)
	}
	if trav.TextureInstallPath != "" {
		t.Fatalf("expected absolute TextureInstallPath to be rejected as empty root, got %q", trav.TextureInstallPath)
	}
	if got := NormalizeShaderSubdir(`C:\Windows\System32`, "shaders"); got != "" {
		t.Fatalf("expected Windows drive prefix to be rejected, got %q", got)
	}

	idx := Index{ShaderPacks: packs}
	if got, ok := idx.FindShaderPack("SweetFX"); !ok || got.ID != "sweetfx" {
		t.Fatalf("FindShaderPack(SweetFX) = (%+v, %v), want sweetfx", got, ok)
	}
	if got, ok := idx.FindShaderPack("Lilium's HDR Shaders"); !ok || got.ID != "lilium-hdr" {
		t.Fatalf("FindShaderPack(Lilium name) = (%+v, %v), want lilium-hdr", got, ok)
	}
	if req := idx.RequiredShaderPacks(); len(req) != 1 || req[0].ID != "standard-effects" {
		t.Fatalf("RequiredShaderPacks() = %+v, want [standard-effects]", req)
	}
}

func TestLoadOrRefreshShaderPacks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shaders":
			_, _ = w.Write([]byte(sampleEffectPackagesINI))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(filepath.Join(t.TempDir(), "catalog.json"))
	client.HTTPClient = srv.Client()
	client.ReShadeTagsURL = srv.URL + "/404"
	client.OptiScalerReleasesURL = srv.URL + "/404"
	client.RenoDXModsURL = srv.URL + "/404"
	client.RenoDXSnapshotURL = srv.URL + "/404"
	client.ShaderPacksURL = srv.URL + "/shaders"

	idx, err := client.LoadOrRefreshShaderPacks(t.Context())
	if err != nil {
		t.Fatalf("LoadOrRefreshShaderPacks failed: %v", err)
	}
	if len(idx.ShaderPacks) != 4 {
		t.Fatalf("expected 4 shader packs, got %d", len(idx.ShaderPacks))
	}

	// Second call should read from fresh cache without error even when server is shut down.
	srv.Close()
	cached, err := client.LoadOrRefreshShaderPacks(t.Context())
	if err != nil {
		t.Fatalf("cached LoadOrRefreshShaderPacks failed: %v", err)
	}
	if len(cached.ShaderPacks) != 4 {
		t.Fatalf("expected 4 cached shader packs, got %d", len(cached.ShaderPacks))
	}
}
