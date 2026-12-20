package fetch

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phergul/solas/internal/catalog"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestShaderStoreInstallUpdateAndRemove(t *testing.T) {
	var sweetFXVersion atomic.Int32
	sweetFXVersion.Store(1)

	stdZip := buildTestZip(t, map[string]string{
		"reshade-shaders-slim/Shaders/ReShade.fxh":     "// core header",
		"reshade-shaders-slim/Shaders/ReShadeUI.fxh":   "// ui header",
		"reshade-shaders-slim/Shaders/DisplayDepth.fx": "// depth",
		"reshade-shaders-slim/Textures/lut.png":        "png-bytes",
		"reshade-shaders-slim/README.md":               "ignored readme",
	})
	sweetV1 := buildTestZip(t, map[string]string{
		"SweetFX-master/Shaders/SMAA.fx":    "// smaa v1",
		"SweetFX-master/Shaders/SMAA.fxh":   "// smaa header",
		"SweetFX-master/Shaders/ASCII.fx":   "// denied fx",
		"SweetFX-master/Shaders/OldOnly.fx": "// removed in v2",
		"SweetFX-master/Textures/smaa.png":  "smaa-tex",
	})
	sweetV2 := buildTestZip(t, map[string]string{
		"SweetFX-master/Shaders/SMAA.fx":     "// smaa v2",
		"SweetFX-master/Shaders/SMAA.fxh":    "// smaa header",
		"SweetFX-master/Shaders/Vibrance.fx": "// new in v2",
		"SweetFX-master/Textures/smaa.png":   "smaa-tex",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/standard.zip":
			_, _ = w.Write(stdZip)
		case "/sweetfx.zip":
			if sweetFXVersion.Load() == 1 {
				_, _ = w.Write(sweetV1)
			} else {
				_, _ = w.Write(sweetV2)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stdPack := catalog.ShaderPack{
		ID:          "standard-effects",
		Name:        "Standard effects",
		DownloadURL: srv.URL + "/standard.zip",
		Required:    true,
	}
	sweetPack := catalog.ShaderPack{
		ID:                 "sweetfx",
		Name:               "SweetFX",
		DownloadURL:        srv.URL + "/sweetfx.zip",
		InstallPath:        "SweetFX",
		TextureInstallPath: "SweetFX",
		DenyEffectFiles:    []string{"ASCII.fx"},
	}
	allPacks := []catalog.ShaderPack{stdPack, sweetPack}

	root := filepath.Join(t.TempDir(), "shaders")
	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()

	// Drop a user custom shader before installing to verify Solas never removes it.
	if _, err := EnsureShadersLayout(root); err != nil {
		t.Fatalf("EnsureShadersLayout failed: %v", err)
	}
	customFile := filepath.Join(root, "Shaders", "MyCustom.fx")
	if err := os.WriteFile(customFile, []byte("// user custom"), 0o644); err != nil {
		t.Fatalf("write custom file: %v", err)
	}

	// InstallWithRequired on SweetFX must auto-install Standard effects first.
	results, err := store.InstallWithRequired(t.Context(), sweetPack, allPacks)
	if err != nil {
		t.Fatalf("InstallWithRequired failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 install results (required + requested), got %d", len(results))
	}

	// Verify expected files and DenyEffectFiles filtering.
	assertExists(t, filepath.Join(root, "Shaders", "ReShade.fxh"))
	assertExists(t, filepath.Join(root, "Shaders", "DisplayDepth.fx"))
	assertExists(t, filepath.Join(root, "Textures", "lut.png"))
	assertExists(t, filepath.Join(root, "Shaders", "SweetFX", "SMAA.fx"))
	assertExists(t, filepath.Join(root, "Shaders", "SweetFX", "SMAA.fxh"))
	assertExists(t, filepath.Join(root, "Shaders", "SweetFX", "OldOnly.fx"))
	assertExists(t, filepath.Join(root, "Textures", "SweetFX", "smaa.png"))
	assertMissing(t, filepath.Join(root, "Shaders", "SweetFX", "ASCII.fx"))
	assertMissing(t, filepath.Join(root, "Shaders", "README.md"))

	// Re-running UpdateAll with unchanged archives should report zero updates.
	summary, err := store.UpdateAll(t.Context(), allPacks)
	if err != nil {
		t.Fatalf("UpdateAll (unchanged) failed: %v", err)
	}
	if len(summary.Updated) != 0 || len(summary.Unchanged) != 2 {
		t.Fatalf("expected 0 updated / 2 unchanged, got %+v", summary)
	}

	// Bump SweetFX to v2: UpdateAll should add Vibrance.fx and remove obsolete OldOnly.fx.
	sweetFXVersion.Store(2)
	summary, err = store.UpdateAll(t.Context(), allPacks)
	if err != nil {
		t.Fatalf("UpdateAll (v2) failed: %v", err)
	}
	if len(summary.Updated) != 1 || summary.Updated[0].ID != "sweetfx" {
		t.Fatalf("expected sweetfx updated, got %+v", summary)
	}
	assertExists(t, filepath.Join(root, "Shaders", "SweetFX", "Vibrance.fx"))
	assertMissing(t, filepath.Join(root, "Shaders", "SweetFX", "OldOnly.fx"))
	assertExists(t, customFile)

	// Remove SweetFX: SweetFX dir should be cleaned up, Standard + custom file preserved.
	removed, err := store.Remove("sweetfx")
	if err != nil {
		t.Fatalf("Remove(sweetfx) failed: %v", err)
	}
	if removed != 4 {
		t.Fatalf("expected 4 removed files for sweetfx, got %d", removed)
	}
	assertMissing(t, filepath.Join(root, "Shaders", "SweetFX"))
	assertMissing(t, filepath.Join(root, "Textures", "SweetFX"))
	assertExists(t, filepath.Join(root, "Shaders", "ReShade.fxh"))
	assertExists(t, customFile)

	// Remove Standard effects: Shaders/ and Textures/ roots and user custom file remain intact.
	if _, err := store.Remove("standard-effects"); err != nil {
		t.Fatalf("Remove(standard-effects) failed: %v", err)
	}
	assertMissing(t, filepath.Join(root, "Shaders", "ReShade.fxh"))
	assertExists(t, filepath.Join(root, "Shaders"))
	assertExists(t, filepath.Join(root, "Textures"))
	assertExists(t, customFile)
}

func TestShaderStoreNestedLayoutAndEffectFilesFilter(t *testing.T) {
	nestedZip := buildTestZip(t, map[string]string{
		"repo-main/reshade-shaders/Shaders/KeepMe.fx":  "// keep",
		"repo-main/reshade-shaders/Shaders/SkipMe.fx":  "// skip",
		"repo-main/reshade-shaders/Shaders/Shared.fxh": "// always keep headers",
		"repo-main/reshade-shaders/Textures/noise.png": "noise",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(nestedZip)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "shaders")
	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()

	pack := catalog.ShaderPack{
		ID:          "nested",
		Name:        "Nested Pack",
		DownloadURL: srv.URL + "/nested.zip",
		InstallPath: "Nested",
		EffectFiles: []string{"KeepMe.fx"},
	}

	res, err := store.Install(t.Context(), pack)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !res.Changed || len(res.Pack.Files) != 3 {
		t.Fatalf("expected 3 extracted files (KeepMe.fx, Shared.fxh, noise.png), got %+v", res.Pack.Files)
	}
	assertExists(t, filepath.Join(root, "Shaders", "Nested", "KeepMe.fx"))
	assertExists(t, filepath.Join(root, "Shaders", "Nested", "Shared.fxh"))
	assertMissing(t, filepath.Join(root, "Shaders", "Nested", "SkipMe.fx"))
	assertExists(t, filepath.Join(root, "Textures", "noise.png"))
}

func TestShaderStoreRejectsZipSlip(t *testing.T) {
	evilZip := buildTestZip(t, map[string]string{
		"repo/Shaders/../../escape.fx": "// bad",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(evilZip)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "shaders")
	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()

	_, err := store.Install(t.Context(), catalog.ShaderPack{
		ID:          "evil",
		Name:        "Evil",
		DownloadURL: srv.URL + "/evil.zip",
	})
	if !errors.Is(err, ErrInvalidShaderArchive) {
		t.Fatalf("expected ErrInvalidShaderArchive for zip-slip entry, got %v", err)
	}
}

func TestShaderStoreGitHubArchiveWithDirectoryEntries(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.Create("flat-pack-main/"); err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("flat-pack-main/MyEffect.fx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("// flat effect")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "shaders")
	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()

	res, err := store.Install(t.Context(), catalog.ShaderPack{
		ID:          "flat-pack",
		Name:        "Flat Pack",
		DownloadURL: srv.URL + "/flat.zip",
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !res.Changed || len(res.Pack.Files) != 1 {
		t.Fatalf("unexpected install result: %+v", res)
	}
	assertExists(t, filepath.Join(root, "Shaders", "MyEffect.fx"))
	assertMissing(t, filepath.Join(root, "Shaders", "flat-pack-main", "MyEffect.fx"))
}

func TestShaderStoreListInstalledDoesNotBlockDuringDownload(t *testing.T) {
	packZip := buildTestZip(t, map[string]string{
		"repo/Shaders/Async.fx": "// async shader",
	})

	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write(packZip)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "shaders")
	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()

	installDone := make(chan error, 1)
	go func() {
		_, err := store.Install(t.Context(), catalog.ShaderPack{
			ID:          "async-pack",
			Name:        "Async Pack",
			DownloadURL: srv.URL + "/async.zip",
		})
		installDone <- err
	}()

	<-started

	listDone := make(chan error, 1)
	go func() {
		_, err := store.ListInstalled()
		listDone <- err
	}()

	select {
	case err := <-listDone:
		if err != nil {
			t.Fatalf("ListInstalled during download failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("ListInstalled blocked while Install HTTP download was in progress")
	}

	close(release)
	if err := <-installDone; err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	installed, err := store.ListInstalled()
	if err != nil || len(installed) != 1 || installed[0].ID != "async-pack" {
		t.Fatalf("ListInstalled after Install = (%+v, %v), want [async-pack]", installed, err)
	}
}

func TestShaderStoreRejectsSymlinkEscape(t *testing.T) {
	packZip := buildTestZip(t, map[string]string{
		"repo/Shaders/EvilLink/Escape.fx": "// escaped",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(packZip)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	outside := filepath.Join(tmp, "outside")
	root := filepath.Join(tmp, "shaders")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureShadersLayout(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Shaders", "EvilLink")); err != nil {
		t.Fatal(err)
	}

	store := NewShaderStore(root)
	store.HTTPClient = srv.Client()
	_, err := store.Install(t.Context(), catalog.ShaderPack{
		ID:          "symlink-escape",
		Name:        "Symlink Escape",
		DownloadURL: srv.URL + "/evil.zip",
	})
	if !errors.Is(err, ErrInvalidShaderArchive) {
		t.Fatalf("expected ErrInvalidShaderArchive for symlink escape, got %v", err)
	}
	assertMissing(t, filepath.Join(outside, "Escape.fx"))
}

func assertExists(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("expected %s to exist: %v", p, err)
	}
}

func assertMissing(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be absent, got err=%v", p, err)
	}
}
