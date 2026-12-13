package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStoreAtomicRoundTripAndDelete(t *testing.T) {
	store := NewStore(t.TempDir())

	// Missing config loads as default with exists=false.
	def, exists, err := store.Load("1091500")
	if err != nil {
		t.Fatalf("Load missing failed: %v", err)
	}
	if exists {
		t.Fatalf("expected exists=false for missing config")
	}
	if def.AppID != "1091500" || def.HDRMode != HDROff || !def.IsDefault() {
		t.Fatalf("unexpected default config: %+v", def)
	}

	want := GameConfig{
		AppID:         "1091500",
		HDRMode:       HDRGamescope,
		WaylandDriver: true,
		Gamescope: GamescopeConfig{
			Enabled:     true,
			Width:       2560,
			Height:      1440,
			RefreshRate: 144,
			VRR:         true,
		},
		MangoHud:    true,
		GameMode:    true,
		LSFGVK:      true,
		NTSync:      true,
		FSR4Upgrade: true,
		Mods: ModsConfig{
			ReShade:          ReShadeAddon,
			RenoDX:           true,
			OptiScaler:       true,
			AltProxyFallback: true,
			ProxyDLL:         "dxgi.dll",
			RenoDXAddon:      "renodx-cp2077.addon64",
		},
		ExtraEnv: map[string]string{
			"PROTON_LOG": "1",
			"FOO":        "bar baz",
		},
		ExtraArgs: []string{"--launcher-skip", "-skipStartScreen"},
	}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Verify no stray temp files remain in games dir.
	entries, err := os.ReadDir(store.GamesDir())
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "1091500.json" {
		t.Fatalf("unexpected games dir entries: %+v", entries)
	}

	got, exists, err := store.Load("1091500")
	if err != nil {
		t.Fatalf("Load saved failed: %v", err)
	}
	if !exists {
		t.Fatalf("expected exists=true after Save")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
	if got.IsDefault() {
		t.Fatalf("expected saved config IsDefault() == false")
	}

	// Overwrite atomically with updated values.
	updated := DefaultGameConfig("1091500")
	updated.HDRMode = HDRWayland
	updated.NTSync = true
	if err := store.Save(updated); err != nil {
		t.Fatalf("second Save failed: %v", err)
	}

	got2, exists, err := store.Load("1091500")
	if err != nil || !exists {
		t.Fatalf("Load updated failed: exists=%v err=%v", exists, err)
	}
	if !reflect.DeepEqual(got2, updated) {
		t.Fatalf("overwrite mismatch:\ngot:  %+v\nwant: %+v", got2, updated)
	}

	// Delete removes file and is idempotent.
	if err := store.Delete("1091500"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if err := store.Delete("1091500"); err != nil {
		t.Fatalf("idempotent Delete failed: %v", err)
	}
	_, exists, err = store.Load("1091500")
	if err != nil || exists {
		t.Fatalf("after Delete: exists=%v err=%v", exists, err)
	}
}

func TestStoreRejectsInvalidAppID(t *testing.T) {
	store := NewStore(t.TempDir())
	for _, bad := range []string{"", "../evil", "123/456", "a.json", "foo bar"} {
		if _, _, err := store.Load(bad); err == nil {
			t.Errorf("Load(%q) succeeded, want error", bad)
		}
		if err := store.Save(GameConfig{AppID: bad}); err == nil {
			t.Errorf("Save(%q) succeeded, want error", bad)
		}
		if err := store.Delete(bad); err == nil {
			t.Errorf("Delete(%q) succeeded, want error", bad)
		}
	}
}

func TestStoreCorruptJSONReturnsError(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(store.GamesDir(), "999.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load("999"); err == nil {
		t.Fatalf("expected error on corrupt JSON")
	}
}

func TestExtraEnvAndArgsHelpers(t *testing.T) {
	env := ParseExtraEnv(`PROTON_LOG=1 CUSTOM="hello world" INVALID =nope`)
	wantEnv := map[string]string{
		"PROTON_LOG": "1",
		"CUSTOM":     "hello world",
	}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Fatalf("ParseExtraEnv = %+v, want %+v", env, wantEnv)
	}
	formatted := FormatExtraEnv(env)
	if !reflect.DeepEqual(ParseExtraEnv(formatted), wantEnv) {
		t.Fatalf("FormatExtraEnv round-trip failed: %q", formatted)
	}

	args := ParseExtraArgs(`--skip-launcher -title "Night City"`)
	wantArgs := []string{"--skip-launcher", "-title", "Night City"}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("ParseExtraArgs = %+v, want %+v", args, wantArgs)
	}
	if !reflect.DeepEqual(ParseExtraArgs(FormatExtraArgs(args)), wantArgs) {
		t.Fatalf("FormatExtraArgs round-trip failed: %q", FormatExtraArgs(args))
	}
}
