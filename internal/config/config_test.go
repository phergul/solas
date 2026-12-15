package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestDefaultLogPathAndRotation(t *testing.T) {
	stateRoot := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateRoot)

	gotPath, err := DefaultLogPath()
	if err != nil {
		t.Fatalf("DefaultLogPath failed: %v", err)
	}
	wantPath := filepath.Join(stateRoot, "solas", "solas.log")
	if gotPath != wantPath {
		t.Fatalf("DefaultLogPath = %q, want %q", gotPath, wantPath)
	}

	// Write enough data to exceed a small rotation threshold on the next InitLogging call.
	logPath, cleanup, err := InitLogging(LogOptions{Path: gotPath, MaxBytes: 64})
	if err != nil {
		t.Fatalf("first InitLogging failed: %v", err)
	}
	if logPath != wantPath {
		t.Fatalf("InitLogging path = %q, want %q", logPath, wantPath)
	}
	slog.Info("first session entry", "detail", strings.Repeat("x", 80))
	cleanup()

	firstRaw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read first log file: %v", err)
	}
	if !strings.Contains(string(firstRaw), "first session entry") {
		t.Fatalf("first log missing expected entry: %s", string(firstRaw))
	}

	// Second InitLogging rotates solas.log -> solas.log.1 and starts fresh.
	_, cleanup2, err := InitLogging(LogOptions{Path: gotPath, MaxBytes: 64})
	if err != nil {
		t.Fatalf("second InitLogging failed: %v", err)
	}
	slog.Info("second session entry")
	cleanup2()

	rotatedRaw, err := os.ReadFile(wantPath + ".1")
	if err != nil {
		t.Fatalf("read rotated log file: %v", err)
	}
	if !strings.Contains(string(rotatedRaw), "first session entry") {
		t.Fatalf("rotated log missing first session entry: %s", string(rotatedRaw))
	}

	secondRaw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read second log file: %v", err)
	}
	if !strings.Contains(string(secondRaw), "second session entry") || strings.Contains(string(secondRaw), "first session entry") {
		t.Fatalf("second log unexpected contents: %s", string(secondRaw))
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	store := NewStore(t.TempDir())

	def, err := store.LoadPreferences()
	if err != nil {
		t.Fatalf("LoadPreferences missing failed: %v", err)
	}
	if def.HideWindowControls || def.ReShadeVersion != "" || def.OptiScalerVersion != "" {
		t.Fatalf("unexpected default Preferences: %+v", def)
	}

	want := Preferences{
		ReShadeVersion:     "6.5.1",
		OptiScalerVersion:  "v0.9.5",
		HideWindowControls: true,
	}
	if err := store.SavePreferences(want); err != nil {
		t.Fatalf("SavePreferences failed: %v", err)
	}
	got, err := store.LoadPreferences()
	if err != nil {
		t.Fatalf("LoadPreferences failed: %v", err)
	}
	if got != want {
		t.Fatalf("LoadPreferences = %+v, want %+v", got, want)
	}
}

func TestNormalizeStripsTraversalModFilenames(t *testing.T) {
	for _, bad := range []string{"../evil.dll", "../../dxgi.dll", "sub/dxgi.dll", `sub\dxgi.dll`, "..", ".", "bad\x00.dll"} {
		cfg := DefaultGameConfig("1091500")
		cfg.Mods.ProxyDLL = bad
		cfg.Mods.RenoDXAddon = bad
		cfg.Normalize()
		if cfg.Mods.ProxyDLL != "" {
			t.Errorf("Normalize kept unsafe ProxyDLL %q -> %q", bad, cfg.Mods.ProxyDLL)
		}
		if cfg.Mods.RenoDXAddon != "" {
			t.Errorf("Normalize kept unsafe RenoDXAddon %q -> %q", bad, cfg.Mods.RenoDXAddon)
		}
	}

	good := DefaultGameConfig("1091500")
	good.Mods.ProxyDLL = " D3D9.DLL "
	good.Mods.RenoDXAddon = " renodx-cyberpunk2077.addon64 "
	good.Normalize()
	if good.Mods.ProxyDLL != "d3d9.dll" || good.Mods.RenoDXAddon != "renodx-cyberpunk2077.addon64" {
		t.Fatalf("Normalize mangled valid filenames: %+v", good.Mods)
	}
}

func TestQuoteShellWordAndConfigP2Invariants(t *testing.T) {
	for _, tok := range []string{"plain", "$HOME/dir", "`id`", "line1\nline2", "a 'b' $c\nnext"} {
		q := QuoteShellWord(tok)
		words := SplitShellWords(q)
		if len(words) != 1 || words[0] != tok {
			t.Errorf("QuoteShellWord(%q) = %q -> SplitShellWords = %q", tok, q, words)
		}
		if tok == "$HOME/dir" && !strings.Contains(q, `\$`) {
			t.Errorf("QuoteShellWord(%q) did not escape $: %q", tok, q)
		}
		if tok == "`id`" && !strings.Contains(q, "\\`") {
			t.Errorf("QuoteShellWord(%q) did not escape backtick: %q", tok, q)
		}
	}

	// ExtraEnv rejects invalid keys with '=' or NUL.
	cfg := DefaultGameConfig("1091500")
	cfg.ExtraEnv = map[string]string{
		"GOOD":      "1",
		"BAD=KEY":   "2",
		"BAD\x00K":  "3",
		" TRIMMED ": "4",
	}
	cfg.Normalize()
	if len(cfg.ExtraEnv) != 2 || cfg.ExtraEnv["GOOD"] != "1" || cfg.ExtraEnv["TRIMMED"] != "4" {
		t.Fatalf("unexpected normalized ExtraEnv: %+v", cfg.ExtraEnv)
	}

	// IsDefault accounts for Gamescope dimensions and Mods sub-fields.
	gs := DefaultGameConfig("1091500")
	gs.Gamescope.Width = 1920
	if gs.IsDefault() {
		t.Errorf("expected IsDefault() == false when Gamescope.Width is set")
	}
	ms := DefaultGameConfig("1091500")
	ms.Mods.AltProxyFallback = true
	if ms.IsDefault() {
		t.Errorf("expected IsDefault() == false when Mods.AltProxyFallback is set")
	}

	// Store.Load enforces AppID from filename rather than trusting spoofed app_id in JSON.
	store := NewStore(t.TempDir())
	p, err := store.GamePath("1091500")
	if err != nil {
		t.Fatalf("GamePath failed: %v", err)
	}
	if err := WriteFileAtomic(p, []byte(`{"app_id":"999999","mangohud":true}`), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}
	loaded, exists, err := store.Load("1091500")
	if err != nil || !exists || loaded.AppID != "1091500" || !loaded.MangoHud {
		t.Fatalf("Store.Load(1091500) = (%+v, %v, %v), want AppID=1091500 MangoHud=true", loaded, exists, err)
	}
}

func TestConfigHelpersAndSplitShellWordsEdgeCases(t *testing.T) {
	cfg := DefaultGameConfig("1091500")
	if cfg.UsesGamescope() {
		t.Errorf("default config should not use gamescope")
	}
	cfg.HDRMode = HDRGamescope
	if !cfg.UsesGamescope() {
		t.Errorf("HDRGamescope should report UsesGamescope() == true")
	}
	cfg.HDRMode = HDROff
	cfg.Gamescope.Enabled = true
	if !cfg.UsesGamescope() {
		t.Errorf("Gamescope.Enabled should report UsesGamescope() == true")
	}

	// WithRenoDXFallback fills addon only when RenoDX is enabled, unset, and valid filename.
	rCfg := DefaultGameConfig("1091500")
	rCfg.Mods.RenoDX = true
	if got := rCfg.WithRenoDXFallback("../evil.addon64").Mods.RenoDXAddon; got != "" {
		t.Errorf("WithRenoDXFallback accepted traversal path: %q", got)
	}
	if got := rCfg.WithRenoDXFallback("renodx-cyberpunk.addon64").Mods.RenoDXAddon; got != "renodx-cyberpunk.addon64" {
		t.Errorf("WithRenoDXFallback = %q, want renodx-cyberpunk.addon64", got)
	}
	rCfg.Mods.RenoDXAddon = "custom.addon64"
	if got := rCfg.WithRenoDXFallback("renodx-cyberpunk.addon64").Mods.RenoDXAddon; got != "custom.addon64" {
		t.Errorf("WithRenoDXFallback overwrote explicit addon: %q", got)
	}

	// SplitShellWords edge cases: quotes, escapes, whitespace, empty input.
	if got := SplitShellWords("   \t  "); len(got) != 0 {
		t.Errorf("SplitShellWords whitespace = %q, want empty", got)
	}
	words := SplitShellWords(`--flag "two words" 'single $quoted' escaped\ space "a\"b"`)
	want := []string{"--flag", "two words", "single $quoted", "escaped space", `a"b`}
	if len(words) != len(want) {
		t.Fatalf("SplitShellWords len = %d (%q), want %d (%q)", len(words), words, len(want), want)
	}
	for i := range want {
		if words[i] != want[i] {
			t.Errorf("SplitShellWords[%d] = %q, want %q", i, words[i], want[i])
		}
	}
}
