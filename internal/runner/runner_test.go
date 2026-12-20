package runner

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/safeio"
)

func TestResolveAppIDPriority(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "STEAM_COMPAT_APP_ID wins over SteamAppId and SteamGameId",
			env:  []string{"SteamGameId=300", "SteamAppId=200", "STEAM_COMPAT_APP_ID=100"},
			want: "100",
		},
		{
			name: "SteamAppId wins over SteamGameId",
			env:  []string{"SteamGameId=300", "SteamAppId=200"},
			want: "200",
		},
		{
			name: "SteamGameId fallback",
			env:  []string{"SteamGameId=300"},
			want: "300",
		},
		{
			name: "ignores zero and empty values",
			env:  []string{"STEAM_COMPAT_APP_ID=0", "SteamAppId=", "SteamGameId=1091500"},
			want: "1091500",
		},
		{
			name: "missing returns empty",
			env:  []string{"PATH=/usr/bin"},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveAppID(tc.env); got != tc.want {
				t.Errorf("ResolveAppID() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMergeEnvAppendsWineDLLOverrides(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"WINEDLLOVERRIDES=nvapi64=n;d3d11=b",
		"DXVK_HDR=0",
	}
	planEnv := map[string]string{
		"WINEDLLOVERRIDES":  "dxgi=n,b;d3dcompiler_47=n;nvapi64=n",
		"DXVK_HDR":          "1",
		"PROTON_USE_NTSYNC": "1",
	}

	got := MergeEnv(base, planEnv)
	gotMap := envToMap(got)

	// Base slice must not be mutated.
	if base[1] != "WINEDLLOVERRIDES=nvapi64=n;d3d11=b" {
		t.Fatalf("MergeEnv mutated base slice: %q", base[1])
	}

	wantOverrides := "nvapi64=n;d3d11=b;dxgi=n,b;d3dcompiler_47=n"
	if gotMap["WINEDLLOVERRIDES"] != wantOverrides {
		t.Errorf("WINEDLLOVERRIDES = %q, want %q", gotMap["WINEDLLOVERRIDES"], wantOverrides)
	}
	if gotMap["DXVK_HDR"] != "1" {
		t.Errorf("DXVK_HDR = %q, want 1", gotMap["DXVK_HDR"])
	}
	if gotMap["PROTON_USE_NTSYNC"] != "1" {
		t.Errorf("PROTON_USE_NTSYNC = %q, want 1", gotMap["PROTON_USE_NTSYNC"])
	}
	if gotMap["PATH"] != "/usr/bin" {
		t.Errorf("PATH = %q, want /usr/bin", gotMap["PATH"])
	}
}

func TestPreparePassThroughWhenUnconfigured(t *testing.T) {
	store := config.NewStore(t.TempDir())
	baseEnv := []string{"STEAM_COMPAT_APP_ID=1245620", "WINEDLLOVERRIDES=foo=n"}
	args := []string{"--", "/usr/bin/reaper", "SteamLaunch", "--", "game.exe"}

	argv, env, err := Prepare(args, baseEnv, store)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	wantArgv := []string{"/usr/bin/reaper", "SteamLaunch", "--", "game.exe"}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %v, want %v", argv, wantArgv)
	}
	if !reflect.DeepEqual(env, baseEnv) {
		t.Errorf("env = %v, want %v", env, baseEnv)
	}
}

func TestPrepareConfiguredGame(t *testing.T) {
	store := config.NewStore(t.TempDir())
	cfg := config.GameConfig{
		AppID: "1091500",
		Tweaks: map[string]any{
			"hdr_mode":               "gamescope",
			"gamemode":               true,
			"mangohud":               true,
			"ntsync":                 true,
			"gamescope.width":        2560,
			"gamescope.height":       1440,
			"gamescope.refresh_rate": 144,
			"gamescope.vrr":          true,
		},
		Mods:      config.ModsConfig{OptiScaler: true, RenoDX: true},
		ExtraArgs: []string{"--launcher-skip"},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	baseEnv := []string{
		"SteamAppId=1091500",
		"WINEDLLOVERRIDES=existing=n",
	}
	args := []string{"--", "/path/to/proton", "waitforexitandrun", "Cyberpunk2077.exe"}

	argv, env, err := Prepare(args, baseEnv, store)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	wantArgv := []string{
		"gamescope", "-W", "2560", "-H", "1440", "-r", "144", "-f", "--hdr-enabled", "--adaptive-sync", "--",
		"gamemoderun",
		"mangohud",
		"/path/to/proton", "waitforexitandrun", "Cyberpunk2077.exe",
		"--launcher-skip",
	}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv =\n  %v\nwant:\n  %v", argv, wantArgv)
	}

	gotMap := envToMap(env)
	if gotMap["WINEDLLOVERRIDES"] != "existing=n;dxgi=n,b;d3dcompiler_47=n" {
		t.Errorf("WINEDLLOVERRIDES = %q", gotMap["WINEDLLOVERRIDES"])
	}
	if gotMap["DXVK_HDR"] != "1" {
		t.Errorf("DXVK_HDR = %q, want 1", gotMap["DXVK_HDR"])
	}
	if gotMap["PROTON_USE_NTSYNC"] != "1" {
		t.Errorf("PROTON_USE_NTSYNC = %q, want 1", gotMap["PROTON_USE_NTSYNC"])
	}
}

func TestPrepareLegacyConfigJSONOnDisk(t *testing.T) {
	store := config.NewStore(t.TempDir())
	p, err := store.GamePath("1091500")
	if err != nil {
		t.Fatalf("GamePath: %v", err)
	}
	legacy := `{
		"app_id": "1091500",
		"hdr_mode": "gamescope",
		"gamescope": {"width": 1920, "height": 1080, "vrr": true},
		"gamemode": true,
		"ntsync": true
	}`
	if err := safeio.WriteFileAtomic(p, []byte(legacy), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}

	argv, env, err := Prepare([]string{"--", "/path/to/proton", "run", "game.exe"}, []string{"SteamAppId=1091500"}, store)
	if err != nil {
		t.Fatalf("Prepare legacy: %v", err)
	}
	wantArgv := []string{
		"gamescope", "-W", "1920", "-H", "1080", "-f", "--hdr-enabled", "--adaptive-sync", "--",
		"gamemoderun",
		"/path/to/proton", "run", "game.exe",
	}
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %v, want %v", argv, wantArgv)
	}
	m := envToMap(env)
	if m["DXVK_HDR"] != "1" || m["PROTON_USE_NTSYNC"] != "1" {
		t.Errorf("unexpected env from legacy config: %+v", m)
	}
}

func TestPreparePersistedProxyDLLForDX9AndOpenGL(t *testing.T) {
	tests := []struct {
		name     string
		appID    string
		api      inspect.GraphicsAPI
		proxyDLL string
		wantOV   string
	}{
		{
			name:     "DX9 persisted d3d9.dll",
			appID:    "22380",
			api:      inspect.APIDX9,
			proxyDLL: "d3d9.dll",
			wantOV:   "d3d9=n,b;d3dcompiler_47=n",
		},
		{
			name:     "OpenGL persisted opengl32.dll",
			appID:    "2280",
			api:      inspect.APIOpenGL,
			proxyDLL: "opengl32.dll",
			wantOV:   "opengl32=n,b;d3dcompiler_47=n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := config.NewStore(t.TempDir())
			cfg := config.DefaultGameConfig(tc.appID)
			cfg.Mods = config.ModsConfig{
				ReShade:  config.ReShadeStandard,
				ProxyDLL: tc.proxyDLL,
			}
			if err := store.Save(cfg); err != nil {
				t.Fatalf("Save failed: %v", err)
			}

			// Verify runner matches what planner.Build produces with full binary analysis.
			previewPlan := planner.Build(cfg, inspect.Analysis{GraphicsAPIs: []inspect.GraphicsAPI{tc.api}})
			_, env, err := Prepare([]string{"--", "/path/to/proton", "run", "game.exe"}, []string{"SteamAppId=" + tc.appID}, store)
			if err != nil {
				t.Fatalf("Prepare failed: %v", err)
			}
			gotOV := envToMap(env)["WINEDLLOVERRIDES"]
			if gotOV != tc.wantOV {
				t.Errorf("WINEDLLOVERRIDES = %q, want %q", gotOV, tc.wantOV)
			}
			if gotOV != previewPlan.WineDLLOverrides {
				t.Errorf("runner WINEDLLOVERRIDES %q != preview %q", gotOV, previewPlan.WineDLLOverrides)
			}
		})
	}
}

func TestPrepareMissingCommandErrors(t *testing.T) {
	store := config.NewStore(t.TempDir())
	if _, _, err := Prepare([]string{"--"}, nil, store); err == nil {
		t.Fatalf("expected error for missing command after --")
	}
	if _, _, err := Prepare(nil, nil, store); err == nil {
		t.Fatalf("expected error for empty args")
	}
	for _, bad := range [][]string{
		{"--app-id"},
		{"--app-id="},
		{"--app-id", "--", "/usr/bin/true"},
		{"--unknown-flag", "--", "/usr/bin/true"},
	} {
		_, _, err := ParseRunArgs(bad)
		if !errors.Is(err, ErrUsage) {
			t.Errorf("ParseRunArgs(%v) err = %v, want ErrUsage", bad, err)
		}
	}
}

func TestPrepareCorruptConfigPassesThroughAndMergeEnvDedupsKeys(t *testing.T) {
	store := config.NewStore(t.TempDir())
	cfgPath, err := store.GamePath("1091500")
	if err != nil {
		t.Fatalf("GamePath failed: %v", err)
	}
	if err := safeio.WriteFileAtomic(cfgPath, []byte("{corrupt json"), 0o644); err != nil {
		t.Fatalf("write corrupt config: %v", err)
	}

	baseEnv := []string{"SteamAppId=1091500", "PATH=/usr/bin"}
	argv, env, err := Prepare([]string{"--", "/usr/bin/true"}, baseEnv, store)
	if err != nil {
		t.Fatalf("corrupt config should warn and pass through, got err: %v", err)
	}
	if !reflect.DeepEqual(argv, []string{"/usr/bin/true"}) || !reflect.DeepEqual(env, baseEnv) {
		t.Fatalf("unexpected pass-through result: argv=%v env=%v", argv, env)
	}

	// Duplicate keys in baseEnv must collapse cleanly when overridden by planEnv.
	merged := MergeEnv(
		[]string{"DXVK_HDR=0", "DXVK_HDR=0", "WINEDLLOVERRIDES=dxgi=b", "WINEDLLOVERRIDES=d3d11=b"},
		map[string]string{"DXVK_HDR": "1", "WINEDLLOVERRIDES": "dxgi=n,b"},
	)
	hdrCount := 0
	ovCount := 0
	for _, e := range merged {
		if strings.HasPrefix(e, "DXVK_HDR=") {
			hdrCount++
			if e != "DXVK_HDR=1" {
				t.Errorf("unexpected DXVK_HDR entry %q", e)
			}
		}
		if strings.HasPrefix(e, "WINEDLLOVERRIDES=") {
			ovCount++
			if e != "WINEDLLOVERRIDES=dxgi=n,b;d3d11=b" {
				t.Errorf("unexpected WINEDLLOVERRIDES entry %q", e)
			}
		}
	}
	if hdrCount != 1 || ovCount != 1 {
		t.Errorf("expected single DXVK_HDR and WINEDLLOVERRIDES entries, got hdr=%d ov=%d in %v", hdrCount, ovCount, merged)
	}

	// lookPathInEnv resolves binaries from merged PATH.
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "my-test-wrapper")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	gotPath, err := lookPathInEnv("my-test-wrapper", []string{"PATH=" + binDir})
	if err != nil || gotPath != fakeBin {
		t.Fatalf("lookPathInEnv = (%q, %v), want %q", gotPath, err, fakeBin)
	}
}

func TestParseRunArgsErrorsAndExtraEnvOverrides(t *testing.T) {
	badCases := [][]string{
		{"--app-id"},
		{"--app-id="},
		{"--app-id", ""},
		{"--unknown-flag", "--", "/usr/bin/true"},
		{"--"},
	}
	for _, args := range badCases {
		if _, _, err := ParseRunArgs(args); !errors.Is(err, ErrUsage) {
			t.Errorf("ParseRunArgs(%q) err = %v, want ErrUsage", args, err)
		}
	}

	cmd, appID, err := ParseRunArgs([]string{"--app-id=1091500", "--", "/usr/bin/env", "--flag"})
	if err != nil || appID != "1091500" || !reflect.DeepEqual(cmd, []string{"/usr/bin/env", "--flag"}) {
		t.Fatalf("ParseRunArgs(--app-id=1091500) = (%q, %q, %v)", cmd, appID, err)
	}

	// ExtraEnv overrides baseEnv values while preserving unrelated keys.
	store := config.NewStore(t.TempDir())
	cfg := config.DefaultGameConfig("1091500")
	cfg.ExtraEnv = map[string]string{"FOO": "override", "NEW_KEY": "val"}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save: %v", err)
	}
	_, env, err := Prepare([]string{"--app-id=1091500", "--", "/usr/bin/true"}, []string{"FOO=orig", "KEEP=1"}, store)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	m := envToMap(env)
	if m["FOO"] != "override" || m["NEW_KEY"] != "val" || m["KEEP"] != "1" {
		t.Errorf("unexpected merged env: %+v", m)
	}
}

func TestPrepareModsOnlyWithoutTweaksMatchesPlannerBuild(t *testing.T) {
	store := config.NewStore(t.TempDir())
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods = config.ModsConfig{
		SpecialK:     true,
		OptiScaler:   true,
		Luma:         true,
		DLSSSpoofing: true,
		ProxyDLL:     "d3d11.dll",
	}
	cfg.ExtraArgs = []string{"-skipintro"}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save: %v", err)
	}

	baseEnv := []string{"SteamAppId=1091500", "WINEDLLOVERRIDES=existing=b"}
	cmd := []string{"/path/to/proton", "waitforexitandrun", "game.exe"}
	argv, env, err := Prepare(append([]string{"--"}, cmd...), baseEnv, store)
	if err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}

	fullPlan := planner.Build(cfg, inspect.Analysis{})
	wantArgv := fullPlan.EffectiveCommand(cmd)
	wantEnv := MergeEnv(baseEnv, fullPlan.Env)
	if !reflect.DeepEqual(argv, wantArgv) {
		t.Errorf("argv = %v, want %v", argv, wantArgv)
	}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env = %v, want %v", env, wantEnv)
	}
}

func envToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}
