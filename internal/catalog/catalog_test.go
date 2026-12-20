package catalog

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefreshAndResolveReShadeVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reshade":
			_, _ = w.Write([]byte(`[
				{"name": "v6.4.1"},
				{"name": "v6.10.0"},
				{"name": "v6.5.0"},
				{"name": "not-a-version"}
			]`))
		case "/optiscaler":
			_, _ = w.Write([]byte(`[
				{"tag_name": "v0.7.7-pre11", "prerelease": true, "assets": [{"name": "source.zip", "browser_download_url": "https://example.invalid/source.zip"}, {"name": "OptiScaler_v0.7.7-pre11.7z", "browser_download_url": "https://example.invalid/opti.7z"}]},
				{"tag_name": "v0.7.6", "prerelease": false, "assets": [{"name": "OptiScaler_v0.7.6.7z", "browser_download_url": "https://example.invalid/opti76.7z"}]},
				{"tag_name": "v0.7.8-draft", "draft": true}
			]`))
		case "/specialk":
			_, _ = w.Write([]byte(`[
				{"tag_name": "SK_26_5_15", "prerelease": false, "assets": [{"name": "SKIF.zip", "browser_download_url": "https://example.invalid/skif.zip"}, {"name": "SpecialK.7z", "browser_download_url": "https://example.invalid/SpecialK_26.7z"}]},
				{"tag_name": "SK_25_11_1", "prerelease": false, "assets": [{"name": "SpecialK.7z", "browser_download_url": "https://example.invalid/SpecialK_25.7z"}]}
			]`))
		case "/luma":
			_, _ = w.Write([]byte(`[
				{"tag_name": "v1.0", "assets": [
					{"name": "Luma-Prey.zip", "browser_download_url": "https://example.invalid/Luma-Prey.zip", "size": 4096},
					{"name": "Luma-BioShock_Series-x32.zip", "browser_download_url": "https://example.invalid/Luma-BioShock_Series-x32.zip", "size": 2048}
				]}
			]`))
		case "/renodx-mods":
			_, _ = w.Write([]byte(`| Name | Maintainer | Snapshot |
| --- | --- | --- |
| Cyberpunk 2077 | clshortfuse | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-cp2077.addon64) |
`))
		case "/renodx-snapshot":
			_, _ = w.Write([]byte(`{
				"tag_name": "snapshot",
				"assets": [
					{"name": "renodx-cp2077.addon64", "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-cp2077.addon64", "size": 1024}
				]
			}`))
		case "/shaders":
			_, _ = w.Write([]byte(sampleEffectPackagesINI))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "catalog.json")
	client := NewClient(cachePath)
	client.HTTPClient = srv.Client()
	client.ReShadeTagsURL = srv.URL + "/reshade"
	client.OptiScalerReleasesURL = srv.URL + "/optiscaler"
	client.SpecialKReleasesURL = srv.URL + "/specialk"
	client.RenoDXModsURL = srv.URL + "/renodx-mods"
	client.RenoDXSnapshotURL = srv.URL + "/renodx-snapshot"
	client.LumaReleasesURL = srv.URL + "/luma"
	client.ShaderPacksURL = srv.URL + "/shaders"

	idx, err := client.Refresh(t.Context())
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	if len(idx.ReShade) != 3 {
		t.Fatalf("expected 3 reshade releases, got %d: %+v", len(idx.ReShade), idx.ReShade)
	}
	if idx.ReShade[0].Version != "6.10.0" || idx.ReShade[1].Version != "6.5.0" || idx.ReShade[2].Version != "6.4.1" {
		t.Fatalf("unexpected reshade sort order: %+v", idx.ReShade)
	}

	if len(idx.OptiScaler) != 2 {
		t.Fatalf("expected 2 optiscaler releases (draft skipped), got %d", len(idx.OptiScaler))
	}
	if idx.OptiScaler[0].Version != "v0.7.7-pre11" || idx.OptiScaler[0].AssetURL != "https://example.invalid/opti.7z" {
		t.Fatalf("unexpected first optiscaler release: %+v", idx.OptiScaler[0])
	}

	// Reload from disk and resolve Latest without hitting network.
	loaded, err := client.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(loaded.ReShade) != 3 {
		t.Fatalf("expected 3 loaded reshade releases, got %d", len(loaded.ReShade))
	}
	if len(loaded.RenoDX) != 1 || len(loaded.RenoDXAssets) != 1 {
		t.Fatalf("expected cached renodx mods & assets, got mods=%d assets=%d", len(loaded.RenoDX), len(loaded.RenoDXAssets))
	}
	if len(loaded.ShaderPacks) != 4 {
		t.Fatalf("expected 4 cached shader packs, got %d", len(loaded.ShaderPacks))
	}

	v, err := client.ResolveReShadeVersion(t.Context(), "", nil)
	if err != nil || v != "6.10.0" {
		t.Fatalf("ResolveReShadeVersion(latest) = (%q, %v), want 6.10.0", v, err)
	}

	v, err = client.ResolveReShadeVersion(t.Context(), "6.4.1", nil)
	if err != nil || v != "6.4.1" {
		t.Fatalf("ResolveReShadeVersion(pinned) = (%q, %v), want 6.4.1", v, err)
	}

	optiLatest, err := client.ResolveOptiScalerRelease(t.Context(), "", nil)
	if err != nil || optiLatest.Version != "v0.7.6" || optiLatest.AssetURL != "https://example.invalid/opti76.7z" {
		t.Fatalf("ResolveOptiScalerRelease(latest) = (%+v, %v), want stable v0.7.6", optiLatest, err)
	}

	optiPre, err := client.ResolveOptiScalerRelease(t.Context(), "0.7.7-pre11", nil)
	if err != nil || optiPre.Version != "v0.7.7-pre11" || optiPre.AssetURL != "https://example.invalid/opti.7z" {
		t.Fatalf("ResolveOptiScalerRelease(pinned prerelease) = (%+v, %v), want v0.7.7-pre11 with .7z URL", optiPre, err)
	}

	optiPinned, err := client.ResolveOptiScalerRelease(t.Context(), "0.7.6", nil)
	if err != nil || optiPinned.Version != "v0.7.6" || optiPinned.AssetURL != "https://example.invalid/opti76.7z" {
		t.Fatalf("ResolveOptiScalerRelease(pinned) = (%+v, %v), want v0.7.6", optiPinned, err)
	}

	skLatest, err := client.ResolveSpecialKRelease(t.Context(), "", nil)
	if err != nil || skLatest.Version != "SK_26_5_15" || skLatest.AssetURL != "https://example.invalid/SpecialK_26.7z" {
		t.Fatalf("ResolveSpecialKRelease(latest) = (%+v, %v), want SK_26_5_15", skLatest, err)
	}
	if len(loaded.Luma) != 2 {
		t.Fatalf("expected 2 cached luma assets, got %d", len(loaded.Luma))
	}
}

func TestResolveReShadeVersionOfflineCacheFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	client := NewClient(filepath.Join(t.TempDir(), "catalog.json"))
	client.HTTPClient = srv.Client()
	client.ReShadeTagsURL = srv.URL + "/reshade"
	client.OptiScalerReleasesURL = srv.URL + "/optiscaler"
	client.SpecialKReleasesURL = srv.URL + "/specialk"
	client.RenoDXModsURL = srv.URL + "/renodx-mods"
	client.RenoDXSnapshotURL = srv.URL + "/renodx-snapshot"
	client.LumaReleasesURL = srv.URL + "/luma"
	client.ShaderPacksURL = srv.URL + "/shaders"

	v, err := client.ResolveReShadeVersion(t.Context(), "", []string{"6.4.1", "6.6.0"})
	if err != nil {
		t.Fatalf("expected offline fallback to cached versions, got error: %v", err)
	}
	if v != "6.6.0" {
		t.Fatalf("expected newest cached version 6.6.0, got %q", v)
	}

	optiRel, err := client.ResolveOptiScalerRelease(t.Context(), "", []string{"v0.7.5", "v0.7.7"})
	if err != nil || optiRel.Version != "v0.7.7" {
		t.Fatalf("ResolveOptiScalerRelease(offline latest) = (%+v, %v), want v0.7.7", optiRel, err)
	}

	optiPinned, err := client.ResolveOptiScalerRelease(t.Context(), "0.7.5", []string{"v0.7.5", "v0.7.7"})
	if err != nil || optiPinned.Version != "v0.7.5" {
		t.Fatalf("ResolveOptiScalerRelease(offline pinned) = (%+v, %v), want v0.7.5", optiPinned, err)
	}
}

func TestOptiScalerReleaseParsesDigestAndRejectsInsecureHTTP(t *testing.T) {
	wantSHA := strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/optiscaler" {
			_, _ = w.Write([]byte(`[{"tag_name":"v0.9.5","assets":[{"name":"OptiScaler_v0.9.5.7z","browser_download_url":"https://example.invalid/OptiScaler_v0.9.5.7z","digest":"sha256:` + wantSHA + `"}]}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := NewClient(filepath.Join(t.TempDir(), "catalog.json"))
	client.HTTPClient = srv.Client()
	client.OptiScalerReleasesURL = srv.URL + "/optiscaler"

	rels, err := client.fetchOptiScalerReleases(t.Context())
	if err != nil {
		t.Fatalf("fetchOptiScalerReleases failed: %v", err)
	}
	if len(rels) != 1 || rels[0].SHA256 != wantSHA {
		t.Fatalf("expected OptiScaler release SHA256 %s, got %+v", wantSHA, rels)
	}

	if err := validateCatalogURL("http://example.com/catalog.json"); err == nil {
		t.Fatalf("expected insecure non-loopback HTTP URL to be rejected")
	}
	if err := validateCatalogURL("file:///etc/passwd"); err == nil {
		t.Fatalf("expected non-HTTP scheme URL to be rejected")
	}
}

func TestCompareVersionsDescAndOptiScalerAssetScoring(t *testing.T) {
	if CompareVersionsDesc("v0.7.7", "v0.7.7-pre11") >= 0 {
		t.Fatalf("expected stable v0.7.7 to sort newer than v0.7.7-pre11")
	}
	if CompareVersionsDesc("v0.7.7-pre11", "v0.7.7-pre9") >= 0 {
		t.Fatalf("expected v0.7.7-pre11 to sort newer than v0.7.7-pre9")
	}
	if scoreOptiScalerAsset("OptiScaler_v0.7.7.7z") <= scoreOptiScalerAsset("OptiScaler_v0.7.7_PDB.7z") {
		t.Fatalf("expected main archive to score higher than PDB archive")
	}
	if scoreOptiScalerAsset("OptiScaler_v0.7.7.7z") <= scoreOptiScalerAsset("OptiScaler_v0.7.7_Debug.7z") {
		t.Fatalf("expected main archive to score higher than Debug archive")
	}
}

func TestCatalogETag304RateLimitAndNoRefreshAmplification(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("If-None-Match") == `"etag-1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"etag-1"`)
		switch r.URL.Path {
		case "/reshade":
			_, _ = w.Write([]byte(`[{"name": "v6.4.1"}]`))
		case "/optiscaler":
			_, _ = w.Write([]byte(`[{"tag_name": "v0.7.6", "assets": [{"name": "OptiScaler_v0.7.6.7z", "browser_download_url": "https://example.invalid/opti76.7z"}]}]`))
		case "/specialk":
			_, _ = w.Write([]byte(`[{"tag_name": "SK_26_5_15", "assets": [{"name": "SpecialK.7z", "browser_download_url": "https://example.invalid/SpecialK.7z"}]}]`))
		case "/luma":
			_, _ = w.Write([]byte(`[{"tag_name": "v1.0", "assets": [{"name": "Luma-Prey.zip", "browser_download_url": "https://example.invalid/Luma-Prey.zip"}]}]`))
		case "/renodx-mods":
			_, _ = w.Write([]byte(`| Name | Snapshot |` + "\n" + `| --- | --- |` + "\n" + `| Test | [dl](https://example.invalid/renodx-test.addon64) |`))
		case "/renodx-snapshot":
			_, _ = w.Write([]byte(`{"tag_name":"snapshot","assets":[]}`))
		case "/shaders":
			_, _ = w.Write([]byte(sampleEffectPackagesINI))
		case "/ratelimit":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1700000000")
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(filepath.Join(t.TempDir(), "catalog.json"))
	client.HTTPClient = srv.Client()
	client.ReShadeTagsURL = srv.URL + "/reshade"
	client.OptiScalerReleasesURL = srv.URL + "/optiscaler"
	client.SpecialKReleasesURL = srv.URL + "/specialk"
	client.RenoDXModsURL = srv.URL + "/renodx-mods"
	client.RenoDXSnapshotURL = srv.URL + "/renodx-snapshot"
	client.LumaReleasesURL = srv.URL + "/luma"
	client.ShaderPacksURL = srv.URL + "/shaders"

	if _, err := client.Refresh(t.Context()); err != nil {
		t.Fatalf("first Refresh failed: %v", err)
	}
	if _, err := client.Refresh(t.Context()); err != nil {
		t.Fatalf("second Refresh (304) failed: %v", err)
	}
	hitsBefore := hits
	if _, err := client.ResolveOptiScalerRelease(t.Context(), "v0.1.0-missing", nil); err == nil {
		t.Fatalf("expected error for missing pinned OptiScaler version")
	}
	if hits != hitsBefore {
		t.Fatalf("expected fresh index not to trigger refresh for missing pinned OptiScaler version (hits %d -> %d)", hitsBefore, hits)
	}

	// Verify rate-limit detection.
	client.ReShadeTagsURL = srv.URL + "/ratelimit"
	_, _, _, err := client.doGetConditional(t.Context(), srv.URL+"/ratelimit", "application/json", "")
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("expected rate-limit error mentioning GITHUB_TOKEN, got %v", err)
	}
}
