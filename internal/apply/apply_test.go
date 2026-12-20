package apply

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func buildTestPE(is64 bool, tag string) []byte {
	const peOffset = 0x80
	var machine uint16 = pe.IMAGE_FILE_MACHINE_I386
	var optMagic uint16 = 0x10b
	var optSize uint16 = 0xe0
	if is64 {
		machine = pe.IMAGE_FILE_MACHINE_AMD64
		optMagic = 0x20b
		optSize = 0xf0
	}

	buf := make([]byte, peOffset+4+20+int(optSize)+len(tag)+16)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOffset)
	copy(buf[peOffset:], []byte{'P', 'E', 0, 0})

	coff := buf[peOffset+4:]
	binary.LittleEndian.PutUint16(coff[0:2], machine)
	binary.LittleEndian.PutUint16(coff[16:18], optSize)
	binary.LittleEndian.PutUint16(coff[18:20], pe.IMAGE_FILE_DLL|pe.IMAGE_FILE_EXECUTABLE_IMAGE)

	opt := buf[peOffset+4+20:]
	binary.LittleEndian.PutUint16(opt[0:2], optMagic)
	if is64 {
		binary.LittleEndian.PutUint32(opt[108:112], 16)
	} else {
		binary.LittleEndian.PutUint32(opt[92:96], 16)
	}
	copy(buf[peOffset+4+20+int(optSize):], []byte(tag))
	return buf
}

func buildTestSFXZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	stub := buildTestPE(true, "reshade-sfx-stub")
	return append(stub, zbuf.Bytes()...)
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestApplyReApplyProxySwitchAndRestoreLifecycle(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "game", "bin", "x64")
	prefixDir := filepath.Join(root, "compatdata", "1091500", "pfx")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	cacheDir := filepath.Join(root, "cache")

	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	if err := os.MkdirAll(prefixDir, 0o755); err != nil {
		t.Fatalf("mkdir prefixDir: %v", err)
	}

	// Pre-existing vendor dxgi.dll and commented ReShade.ini in gameDir.
	origDXGI := []byte("ORIGINAL-VENDOR-DXGI-DLL")
	origReShadeINI := "; Original game ReShade comment\n[GENERAL]\nPerformanceMode=1\n"
	origUserReg := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"d3d11\"=\"native,builtin\"\n\"dxgi\"=\"builtin\"\n"

	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "ReShade.ini"), []byte(origReShadeINI), 0o644); err != nil {
		t.Fatalf("write orig ReShade.ini: %v", err)
	}
	userRegPath := filepath.Join(prefixDir, "user.reg")
	if err := os.WriteFile(userRegPath, []byte(origUserReg), 0o644); err != nil {
		t.Fatalf("write orig user.reg: %v", err)
	}

	// Real fetch client backed by in-memory HTTP transport serving ReShade SFX + d3dcompiler_47.
	reshade64 := buildTestPE(true, "reshade-64-v6.4.1")
	d3dcomp64 := buildTestPE(true, "d3dcompiler-47-x64")
	sfxBytes := buildTestSFXZip(t, map[string][]byte{
		"ReShade64.dll": reshade64,
		"ReShade32.dll": buildTestPE(false, "reshade-32-v6.4.1"),
	})

	fetchClient := fetch.NewClient(cacheDir)
	fetchClient.HTTPClient = &http.Client{
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/ReShade_Setup_6.4.1.exe":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(sfxBytes)), Header: make(http.Header)}, nil
			case "/d3dcompiler_47_x64.dll":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(d3dcomp64)), Header: make(http.Header)}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: make(http.Header)}, nil
			}
		}),
	}

	registry := NewDefaultRegistry(RegistryOptions{
		Client: fetchClient,
		ReShadeSpec: &fetch.ArtifactSpec{
			Name:   "ReShade_Setup_6.4.1.exe",
			URL:    "https://example.invalid/ReShade_Setup_6.4.1.exe",
			SHA256: shaHex(sfxBytes),
		},
		D3DCompiler47X64Spec: &fetch.ArtifactSpec{
			Name:   "d3dcompiler_47_x64.dll",
			URL:    "https://example.invalid/d3dcompiler_47_x64.dll",
			SHA256: shaHex(d3dcomp64),
		},
	})

	mgr := NewManager(backupsDir, shadersDir, registry)
	mgr.Now = func() time.Time { return time.Unix(1750000000, 0) }

	analysis := inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}

	// 1. First Apply (ReShade via dxgi.dll).
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods.ReShade = config.ReShadeStandard
	plan := planner.Build(cfg, analysis)

	res, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	})
	if err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	if !res.Changed || !res.UserRegUpdated {
		t.Errorf("unexpected ApplyResult: %+v", res)
	}

	// Verify deployed DLL bytes.
	gotDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(gotDXGI, reshade64) {
		t.Errorf("deployed dxgi.dll does not match ReShade64.dll")
	}
	gotComp, _ := os.ReadFile(filepath.Join(gameDir, "d3dcompiler_47.dll"))
	if !bytes.Equal(gotComp, d3dcomp64) {
		t.Errorf("deployed d3dcompiler_47.dll mismatch")
	}

	// Verify ReShade.ini preserved comments & settings and added Wine shader paths.
	gotINI, _ := os.ReadFile(filepath.Join(gameDir, "ReShade.ini"))
	for _, want := range []string{
		"; Original game ReShade comment",
		"PerformanceMode=1",
		"EffectSearchPaths=.\\,Z:",
		"TextureSearchPaths=.\\,Z:",
	} {
		if !strings.Contains(string(gotINI), want) {
			t.Errorf("ReShade.ini missing %q:\n%s", want, string(gotINI))
		}
	}

	// Verify user.reg overrides.
	gotReg, _ := os.ReadFile(userRegPath)
	if !strings.Contains(string(gotReg), `"dxgi"="native,builtin"`) || !strings.Contains(string(gotReg), `"d3dcompiler_47"="native"`) {
		t.Errorf("user.reg missing expected overrides:\n%s", string(gotReg))
	}

	// Verify Status reports Applied=true.
	state, err := mgr.Status("1091500")
	if err != nil || !state.Applied || state.Manifest == nil {
		t.Fatalf("Status after apply = (%+v, %v), want Applied=true", state, err)
	}

	// 2. Simulate user customizing ReShade.ini in-game, then re-applying identical plan.
	customINI := string(gotINI) + "CurrentPresetPath=.\\CustomPreset.ini\n"
	if err := os.WriteFile(filepath.Join(gameDir, "ReShade.ini"), []byte(customINI), 0o644); err != nil {
		t.Fatalf("write custom ReShade.ini: %v", err)
	}

	res2, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	})
	if err != nil {
		t.Fatalf("re-Apply failed: %v", err)
	}
	if res2.Changed {
		t.Errorf("idempotent re-Apply reported Changed=true")
	}
	afterReapplyINI, _ := os.ReadFile(filepath.Join(gameDir, "ReShade.ini"))
	if !strings.Contains(string(afterReapplyINI), "CurrentPresetPath=.\\CustomPreset.ini") {
		t.Errorf("re-Apply clobbered user's ReShade.ini preset line")
	}

	// 3. Switch proxy DLL from dxgi.dll to d3d9.dll on re-apply.
	// Original vendor dxgi.dll must be restored, old dxgi user.reg entry reverted to "builtin",
	// and d3d9.dll deployed with "d3d9"="native,builtin".
	cfg.Mods.ProxyDLL = "d3d9.dll"
	planD3D9 := planner.Build(cfg, analysis)
	res3, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       planD3D9,
	})
	if err != nil {
		t.Fatalf("proxy-switch Apply failed: %v", err)
	}
	if !res3.Changed {
		t.Errorf("proxy-switch Apply expected Changed=true")
	}
	restoredDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(restoredDXGI, origDXGI) {
		t.Errorf("switching proxy did not restore original vendor dxgi.dll")
	}
	deployedD3D9, _ := os.ReadFile(filepath.Join(gameDir, "d3d9.dll"))
	if !bytes.Equal(deployedD3D9, reshade64) {
		t.Errorf("switching proxy did not deploy d3d9.dll")
	}
	regAfterSwitch, _ := os.ReadFile(userRegPath)
	if !strings.Contains(string(regAfterSwitch), `"dxgi"="builtin"`) || !strings.Contains(string(regAfterSwitch), `"d3d9"="native,builtin"`) {
		t.Errorf("user.reg after proxy switch unexpected:\n%s", string(regAfterSwitch))
	}

	// Simulate unrelated Wine registry addition before final Restore.
	withRuntimeKey := string(regAfterSwitch) + "\n[Software\\\\GameRuntime] 1750000100\n\"Seen\"=\"yes\"\n"
	if err := os.WriteFile(userRegPath, []byte(withRuntimeKey), 0o644); err != nil {
		t.Fatalf("append runtime key to user.reg: %v", err)
	}

	// 4. Full Restore: clean up d3d9.dll & d3dcompiler_47.dll, restore orig ReShade.ini & dxgi.dll,
	// surgically revert user.reg while preserving [Software\\GameRuntime], and remove backups dir.
	restoreRes, err := mgr.Restore("1091500")
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restoreRes.Restored || !restoreRes.UserRegReverted {
		t.Errorf("unexpected RestoreResult: %+v", restoreRes)
	}

	for _, removed := range []string{"d3d9.dll", "d3dcompiler_47.dll"} {
		if _, err := os.Stat(filepath.Join(gameDir, removed)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be removed on restore, err=%v", removed, err)
		}
	}
	finalDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(finalDXGI, origDXGI) {
		t.Errorf("final dxgi.dll mismatch after restore")
	}
	finalINI, _ := os.ReadFile(filepath.Join(gameDir, "ReShade.ini"))
	if string(finalINI) != origReShadeINI {
		t.Errorf("final ReShade.ini = %q, want %q", string(finalINI), origReShadeINI)
	}
	finalReg, _ := os.ReadFile(userRegPath)
	if !strings.Contains(string(finalReg), `"dxgi"="builtin"`) ||
		strings.Contains(string(finalReg), `"d3d9"`) ||
		strings.Contains(string(finalReg), `"d3dcompiler_47"`) ||
		!strings.Contains(string(finalReg), `[Software\\GameRuntime]`) {
		t.Errorf("final user.reg after restore unexpected:\n%s", string(finalReg))
	}

	stateAfter, err := mgr.Status("1091500")
	if err != nil || stateAfter.Applied {
		t.Errorf("Status after restore = (%+v, %v), want Applied=false", stateAfter, err)
	}
	if _, err := os.Stat(filepath.Join(backupsDir, "1091500")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup directory was not removed after restore")
	}
}

func TestApplyAntiCheatGateAndFailureSafety(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "game")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}

	// Prepare local DLL files for resolver overrides.
	srcReShade := filepath.Join(root, "ReShade64.dll")
	srcComp := filepath.Join(root, "d3dcompiler_47.dll")
	if err := os.WriteFile(srcReShade, buildTestPE(true, "rs"), 0o644); err != nil {
		t.Fatalf("write src reshade: %v", err)
	}
	if err := os.WriteFile(srcComp, buildTestPE(true, "comp"), 0o644); err != nil {
		t.Fatalf("write src comp: %v", err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"reshade":            srcReShade,
			"d3dcompiler_47.dll": srcComp,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	analysis := inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
		AntiCheat:    []inspect.AntiCheat{inspect.AntiCheatEAC},
	}
	cfg := config.DefaultGameConfig("999")
	cfg.Mods.ReShade = config.ReShadeStandard
	plan := planner.Build(cfg, analysis)

	// Blocked without AllowAntiCheat.
	_, err := mgr.Apply(t.Context(), Request{
		AppID:     "999",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if !errors.Is(err, ErrAntiCheatBlocked) {
		t.Fatalf("err = %v, want ErrAntiCheatBlocked", err)
	}
	entries, _ := os.ReadDir(gameDir)
	if len(entries) != 0 {
		t.Errorf("gameDir must remain untouched when anti-cheat blocks apply, got %d files", len(entries))
	}

	// Succeeds when explicitly confirmed.
	res, err := mgr.Apply(t.Context(), Request{
		AppID:          "999",
		TargetDir:      gameDir,
		Arch:           inspect.ArchX64,
		Analysis:       analysis,
		Plan:           plan,
		AllowAntiCheat: true,
	})
	if err != nil {
		t.Fatalf("confirmed Apply failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected Changed=true")
	}

	// Disabling all mods and applying cleanly restores the game directory.
	emptyPlan := planner.Build(config.DefaultGameConfig("999"), analysis)
	resClear, err := mgr.Apply(t.Context(), Request{
		AppID:     "999",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      emptyPlan,
	})
	if err != nil {
		t.Fatalf("Apply with empty plan failed: %v", err)
	}
	if !resClear.Restored {
		t.Errorf("expected Restored=true when clearing active mods")
	}
	entries, _ = os.ReadDir(gameDir)
	if len(entries) != 0 {
		t.Errorf("expected gameDir empty after clearing mods, got %d files", len(entries))
	}
}

func TestApplyArtifactErrorLeavesGameDirUntouched(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "game")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}

	// Empty cache and no URLs -> artifact resolution must fail before creating backups or touching gameDir.
	mgr := NewManager(backupsDir, shadersDir, NewDefaultRegistry(RegistryOptions{
		Client: fetch.NewClient(filepath.Join(root, "cache")),
	}))
	analysis := inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}
	cfg := config.DefaultGameConfig("42")
	cfg.Mods.OptiScaler = true
	plan := planner.Build(cfg, analysis)

	_, err := mgr.Apply(t.Context(), Request{
		AppID:     "42",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Analysis:  analysis,
		Plan:      plan,
	})
	if !errors.Is(err, ErrArtifactUnavailable) {
		t.Fatalf("err = %v, want ErrArtifactUnavailable", err)
	}
	if _, statErr := os.Stat(filepath.Join(backupsDir, "42")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("backup directory must not be created when artifact resolution fails")
	}
	entries, _ := os.ReadDir(gameDir)
	if len(entries) != 0 {
		t.Errorf("gameDir must remain untouched on artifact failure")
	}
}

func TestApplyRollsBackOnMidwayWriteFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test requires non-root user")
	}

	root := t.TempDir()
	gameDir := filepath.Join(root, "game")
	prefixDir := filepath.Join(root, "pfx")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	if err := os.MkdirAll(prefixDir, 0o755); err != nil {
		t.Fatalf("mkdir prefixDir: %v", err)
	}

	origDXGI := []byte("ORIGINAL-DXGI")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}
	userRegPath := filepath.Join(prefixDir, "user.reg")
	if err := os.WriteFile(userRegPath, []byte("WINE REGISTRY Version 2\n\n#arch=win64\n"), 0o644); err != nil {
		t.Fatalf("write user.reg: %v", err)
	}

	srcReShade := filepath.Join(root, "ReShade64.dll")
	srcComp := filepath.Join(root, "d3dcompiler_47.dll")
	if err := os.WriteFile(srcReShade, buildTestPE(true, "rs"), 0o644); err != nil {
		t.Fatalf("write src reshade: %v", err)
	}
	if err := os.WriteFile(srcComp, buildTestPE(true, "comp"), 0o644); err != nil {
		t.Fatalf("write src comp: %v", err)
	}

	// Make prefixDir read-only so atomic write of user.reg fails AFTER DLLs and ReShade.ini are written.
	if err := os.Chmod(prefixDir, 0o555); err != nil {
		t.Fatalf("chmod prefixDir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(prefixDir, 0o755) })

	mgr := NewManager(backupsDir, shadersDir, NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"reshade":            srcReShade,
			"d3dcompiler_47.dll": srcComp,
		},
	}))
	analysis := inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}
	cfg := config.DefaultGameConfig("777")
	cfg.Mods.ReShade = config.ReShadeStandard
	plan := planner.Build(cfg, analysis)

	_, err := mgr.Apply(t.Context(), Request{
		AppID:      "777",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	})
	if err == nil {
		t.Fatalf("expected Apply to fail on unwritable prefixDir")
	}

	// Rollback must have restored original dxgi.dll and removed created d3dcompiler_47.dll & ReShade.ini.
	gotDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(gotDXGI, origDXGI) {
		t.Errorf("rollback failed to restore original dxgi.dll")
	}
	for _, created := range []string{"d3dcompiler_47.dll", "ReShade.ini"} {
		if _, statErr := os.Stat(filepath.Join(gameDir, created)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("rollback left behind %s (err=%v)", created, statErr)
		}
	}
	if _, statErr := os.Stat(filepath.Join(backupsDir, "777")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("rollback left behind backup directory")
	}
}

func TestApplyAndRestoreRenoDXAddonLifecycle(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "game", "bin", "x64")
	prefixDir := filepath.Join(root, "compatdata", "1091500", "pfx")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	cacheDir := filepath.Join(root, "cache")
	catalogPath := filepath.Join(root, "catalog.json")

	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir gameDir: %v", err)
	}
	if err := os.MkdirAll(prefixDir, 0o755); err != nil {
		t.Fatalf("mkdir prefixDir: %v", err)
	}

	origDXGI := []byte("ORIGINAL-GAME-DXGI")
	origUserReg := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"d3d11\"=\"native,builtin\"\n"
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}
	userRegPath := filepath.Join(prefixDir, "user.reg")
	if err := os.WriteFile(userRegPath, []byte(origUserReg), 0o644); err != nil {
		t.Fatalf("write user.reg: %v", err)
	}

	reshadeAddon64 := buildTestPE(true, "reshade-addon-64-v6.5.0")
	reshadeStd64 := buildTestPE(true, "reshade-std-64-v6.5.0")
	d3dcomp64 := buildTestPE(true, "d3dcompiler-47-x64")
	renodxAddon64 := buildTestPE(true, "renodx-cp2077-addon64")

	sfxAddon := buildTestSFXZip(t, map[string][]byte{
		"ReShade64.dll": reshadeAddon64,
		"ReShade32.dll": buildTestPE(false, "reshade-addon-32-v6.5.0"),
	})
	sfxStd := buildTestSFXZip(t, map[string][]byte{
		"ReShade64.dll": reshadeStd64,
		"ReShade32.dll": buildTestPE(false, "reshade-std-32-v6.5.0"),
	})

	// Seed cached catalog.json with RenoDX entry + snapshot asset SHA256.
	catClient := catalog.NewClient(catalogPath)
	if err := catClient.Save(catalog.Index{
		UpdatedAt: time.Now().UTC(),
		ReShade:   []catalog.Release{{Version: "6.5.0"}},
		RenoDX: []catalog.RenoDXMod{
			{
				GameName:   "Cyberpunk 2077",
				SteamAppID: "1091500",
				Addon64:    "renodx-cp2077.addon64",
				Addon64URL: "https://example.invalid/renodx-cp2077.addon64",
			},
		},
		RenoDXAssets: []catalog.RenoDXAsset{
			{
				Name:        "renodx-cp2077.addon64",
				DownloadURL: "https://example.invalid/renodx-cp2077.addon64",
				SHA256:      shaHex(renodxAddon64),
			},
		},
	}); err != nil {
		t.Fatalf("save catalog: %v", err)
	}

	fetchClient := fetch.NewClient(cacheDir)
	fetchClient.HTTPClient = &http.Client{
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/ReShade_Setup_6.5.0_Addon.exe":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(sfxAddon)), Header: make(http.Header)}, nil
			case "/ReShade_Setup_6.5.0.exe":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(sfxStd)), Header: make(http.Header)}, nil
			case "/d3dcompiler_47_x64.dll":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(d3dcomp64)), Header: make(http.Header)}, nil
			case "/renodx-cp2077.addon64":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(renodxAddon64)), Header: make(http.Header)}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found")), Header: make(http.Header)}, nil
			}
		}),
	}

	registry := NewDefaultRegistry(RegistryOptions{
		Client:  fetchClient,
		Catalog: catClient,
		ReShadeAddonSpec: &fetch.ArtifactSpec{
			Name:   "ReShade_Setup_6.5.0_Addon.exe",
			URL:    "https://example.invalid/ReShade_Setup_6.5.0_Addon.exe",
			SHA256: shaHex(sfxAddon),
		},
		ReShadeSpec: &fetch.ArtifactSpec{
			Name:   "ReShade_Setup_6.5.0.exe",
			URL:    "https://example.invalid/ReShade_Setup_6.5.0.exe",
			SHA256: shaHex(sfxStd),
		},
		D3DCompiler47X64Spec: &fetch.ArtifactSpec{
			Name:   "d3dcompiler_47_x64.dll",
			URL:    "https://example.invalid/d3dcompiler_47_x64.dll",
			SHA256: shaHex(d3dcomp64),
		},
	})

	mgr := NewManager(backupsDir, shadersDir, registry)
	mgr.Now = func() time.Time { return time.Unix(1750000000, 0) }

	analysis := inspect.Analysis{
		TargetDir:    gameDir,
		Arch:         inspect.ArchX64,
		GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
	}

	// 1. Unresolved wildcard RenoDX addon must fail safely with ErrArtifactUnavailable before modifying files.
	wildcardCfg := config.DefaultGameConfig("1091500")
	wildcardCfg.Mods.RenoDX = true
	_, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       planner.Build(wildcardCfg, analysis),
	})
	if !errors.Is(err, ErrArtifactUnavailable) {
		t.Fatalf("wildcard RenoDX Apply err = %v, want ErrArtifactUnavailable", err)
	}
	if _, statErr := os.Stat(filepath.Join(backupsDir, "1091500")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("backup directory must not be created when RenoDX addon is unresolved")
	}

	// 2. Apply matched RenoDX addon (with standalone ReShade Standard preserved in config).
	cfg := config.DefaultGameConfig("1091500")
	cfg.Mods.ReShade = config.ReShadeStandard
	cfg.Mods.RenoDX = true
	cfg.Mods.RenoDXAddon = "renodx-cp2077.addon64"
	plan := planner.Build(cfg, analysis)

	res, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	})
	if err != nil {
		t.Fatalf("RenoDX Apply failed: %v", err)
	}
	if !res.Changed || !res.UserRegUpdated {
		t.Errorf("unexpected ApplyResult: %+v", res)
	}

	gotDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(gotDXGI, reshadeAddon64) {
		t.Errorf("expected dxgi.dll to be ReShade Addon x64")
	}
	gotComp, _ := os.ReadFile(filepath.Join(gameDir, "d3dcompiler_47.dll"))
	if !bytes.Equal(gotComp, d3dcomp64) {
		t.Errorf("expected d3dcompiler_47.dll deployed")
	}
	gotAddon, _ := os.ReadFile(filepath.Join(gameDir, "renodx-cp2077.addon64"))
	if !bytes.Equal(gotAddon, renodxAddon64) {
		t.Errorf("expected renodx-cp2077.addon64 deployed")
	}
	gotINI, _ := os.ReadFile(filepath.Join(gameDir, "ReShade.ini"))
	if !strings.Contains(string(gotINI), "[ADDON]") || !strings.Contains(string(gotINI), `AddonPath=.\`) {
		t.Errorf("ReShade.ini missing [ADDON] AddonPath=.\\:\n%s", string(gotINI))
	}
	gotReg, _ := os.ReadFile(userRegPath)
	if !strings.Contains(string(gotReg), `"dxgi"="native,builtin"`) || !strings.Contains(string(gotReg), `"d3dcompiler_47"="native"`) {
		t.Errorf("user.reg missing expected overrides:\n%s", string(gotReg))
	}

	// 3. Re-applying identical RenoDX plan is idempotent.
	res2, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       plan,
	})
	if err != nil {
		t.Fatalf("idempotent RenoDX re-Apply failed: %v", err)
	}
	if res2.Changed {
		t.Errorf("expected idempotent re-Apply Changed=false")
	}

	// 4. Disabling RenoDX while keeping ReShade Standard cleans up .addon64 and swaps dxgi.dll to Standard.
	cfg.Mods.RenoDX = false
	cfg.Mods.RenoDXAddon = ""
	res3, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       planner.Build(cfg, analysis),
	})
	if err != nil {
		t.Fatalf("downgrade RenoDX -> ReShade Standard Apply failed: %v", err)
	}
	if !res3.Changed {
		t.Errorf("expected Changed=true when removing RenoDX")
	}
	if _, statErr := os.Stat(filepath.Join(gameDir, "renodx-cp2077.addon64")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected renodx-cp2077.addon64 removed when RenoDX disabled, statErr=%v", statErr)
	}
	gotStdDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(gotStdDXGI, reshadeStd64) {
		t.Errorf("expected dxgi.dll swapped to ReShade Standard")
	}

	// 5. Re-enable RenoDX and then run full Restore -> original dxgi.dll restored, all mod files & user.reg reverted.
	cfg.Mods.RenoDX = true
	cfg.Mods.RenoDXAddon = "renodx-cp2077.addon64"
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "1091500",
		GameName:   "Cyberpunk 2077",
		TargetDir:  gameDir,
		PrefixPath: prefixDir,
		Arch:       inspect.ArchX64,
		Analysis:   analysis,
		Plan:       planner.Build(cfg, analysis),
	}); err != nil {
		t.Fatalf("re-enable RenoDX Apply failed: %v", err)
	}

	restoreRes, err := mgr.Restore("1091500")
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restoreRes.Restored || !restoreRes.UserRegReverted {
		t.Errorf("unexpected RestoreResult: %+v", restoreRes)
	}
	finalDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	if !bytes.Equal(finalDXGI, origDXGI) {
		t.Errorf("Restore did not restore original vendor dxgi.dll")
	}
	for _, removed := range []string{"renodx-cp2077.addon64", "d3dcompiler_47.dll", "ReShade.ini"} {
		if _, statErr := os.Stat(filepath.Join(gameDir, removed)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("expected %s removed after Restore, statErr=%v", removed, statErr)
		}
	}
	finalReg, _ := os.ReadFile(userRegPath)
	if strings.Contains(string(finalReg), `"dxgi"`) || strings.Contains(string(finalReg), `"d3dcompiler_47"`) ||
		!strings.Contains(string(finalReg), `"d3d11"="native,builtin"`) {
		t.Errorf("unexpected user.reg after Restore:\n%s", string(finalReg))
	}
}

func TestApplyDefersObsoleteBackupDeletionUntilManifestCommit(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "game")
	backupsDir := filepath.Join(root, "backups")
	shadersDir := filepath.Join(root, "shaders")
	srcDir := filepath.Join(root, "src")

	for _, dir := range []string{gameDir, srcDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	origDXGI := []byte("ORIGINAL-DXGI")
	origD3D11 := []byte("ORIGINAL-D3D11")
	if err := os.WriteFile(filepath.Join(gameDir, "dxgi.dll"), origDXGI, 0o644); err != nil {
		t.Fatalf("write orig dxgi.dll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "d3d11.dll"), origD3D11, 0o644); err != nil {
		t.Fatalf("write orig d3d11.dll: %v", err)
	}

	modDLL := filepath.Join(srcDir, "mod.dll")
	if err := os.WriteFile(modDLL, []byte("MOD-DLL"), 0o644); err != nil {
		t.Fatalf("write mod.dll: %v", err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"dxgi.dll":  modDLL,
			"d3d11.dll": modDLL,
			"d3d12.dll": modDLL,
		},
	})
	mgr := NewManager(backupsDir, shadersDir, registry)

	// First apply replaces both pre-existing dxgi.dll and d3d11.dll, creating backups for both.
	plan1 := planner.Plan{
		PrimaryProxy: planner.PlannedFile{Filename: "dxgi.dll", Provider: "ReShade", Role: "primary-proxy"},
		ChainedFiles: []planner.PlannedFile{
			{Filename: "d3d11.dll", Provider: "ReShade", Role: "chained"},
		},
	}
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:     "2000",
		GameName:  "Obsolete Backup Safety",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan1,
	}); err != nil {
		t.Fatalf("initial Apply failed: %v", err)
	}

	// Turn d3d11.dll into a directory so restoring the second obsolete file fails mid-cleanup.
	d3d11Path := filepath.Join(gameDir, "d3d11.dll")
	if err := os.Remove(d3d11Path); err != nil {
		t.Fatalf("remove d3d11.dll: %v", err)
	}
	if err := os.Mkdir(d3d11Path, 0o755); err != nil {
		t.Fatalf("mkdir blocker d3d11.dll: %v", err)
	}

	// Second apply switches to d3d12.dll, making dxgi.dll and d3d11.dll obsolete.
	plan2 := planner.Plan{
		PrimaryProxy: planner.PlannedFile{Filename: "d3d12.dll", Provider: "ReShade", Role: "primary-proxy"},
	}
	_, err := mgr.Apply(t.Context(), Request{
		AppID:     "2000",
		GameName:  "Obsolete Backup Safety",
		TargetDir: gameDir,
		Arch:      inspect.ArchX64,
		Plan:      plan2,
	})
	if err == nil {
		t.Fatalf("expected second Apply to fail when restoring blocked obsolete d3d11.dll")
	}

	// dxgi.dll's backup must still exist because finalManifest was never committed.
	backupDir, err := BackupDir(backupsDir, "2000")
	if err != nil {
		t.Fatalf("BackupDir: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(backupDir, "files", "dxgi.dll")); statErr != nil {
		t.Fatalf("expected dxgi.dll backup to be preserved until finalManifest commits: %v", statErr)
	}

	// Remove the obstacle and verify full Restore succeeds and restores both originals.
	if err := os.Remove(d3d11Path); err != nil {
		t.Fatalf("remove blocker dir: %v", err)
	}
	if _, err := mgr.Restore("2000"); err != nil {
		t.Fatalf("Restore after aborted obsolete cleanup failed: %v", err)
	}
	gotDXGI, _ := os.ReadFile(filepath.Join(gameDir, "dxgi.dll"))
	gotD3D11, _ := os.ReadFile(filepath.Join(gameDir, "d3d11.dll"))
	if !bytes.Equal(gotDXGI, origDXGI) || !bytes.Equal(gotD3D11, origD3D11) {
		t.Fatalf("expected originals restored, got dxgi=%q d3d11=%q", gotDXGI, gotD3D11)
	}
}

func TestLoadManifestAndRestoreRejectPathTraversal(t *testing.T) {
	backupsDir := t.TempDir()
	gameDir := t.TempDir()
	appBackupDir := filepath.Join(backupsDir, "3000")
	if err := os.MkdirAll(appBackupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "rel_path traversal",
			raw:  `{"version":1,"app_id":"3000","target_dir":"` + gameDir + `","files":[{"rel_path":"../outside.dll","action":"created"}]}`,
		},
		{
			name: "backup_file traversal",
			raw:  `{"version":1,"app_id":"3000","target_dir":"` + gameDir + `","files":[{"rel_path":"dxgi.dll","action":"replaced","backup_file":"../secret.bin"}]}`,
		},
		{
			name: "unsupported version",
			raw:  `{"version":99,"app_id":"3000","target_dir":"` + gameDir + `"}`,
		},
	}

	mgr := NewManager(backupsDir, "", nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(appBackupDir, "manifest.json"), []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadManifest(backupsDir, "3000"); err == nil {
				t.Fatalf("LoadManifest accepted tampered manifest %s", tc.name)
			}
			if _, err := mgr.Restore("3000"); err == nil {
				t.Fatalf("Restore accepted tampered manifest %s", tc.name)
			}
		})
	}
}

func TestApplyHandlesMovedDeletedTargetDirAndMovedPrefix(t *testing.T) {
	tmp := t.TempDir()
	backupsDir := filepath.Join(tmp, "backups")
	oldGameDir := filepath.Join(tmp, "old-drive", "Game")
	newGameDir := filepath.Join(tmp, "new-drive", "Game")
	oldPrefix := filepath.Join(tmp, "pfx-old")
	newPrefix := filepath.Join(tmp, "pfx-new")
	for _, d := range []string{oldGameDir, newGameDir, oldPrefix, newPrefix} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	origDLL := []byte("original-dxgi")
	if err := os.WriteFile(filepath.Join(oldGameDir, "dxgi.dll"), origDLL, 0o644); err != nil {
		t.Fatal(err)
	}
	regHeader := "WINE REGISTRY Version 2\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"existing\"=\"native\"\n"
	if err := os.WriteFile(filepath.Join(oldPrefix, "user.reg"), []byte(regHeader), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newPrefix, "user.reg"), []byte(regHeader), 0o644); err != nil {
		t.Fatal(err)
	}

	modSrc := filepath.Join(tmp, "reshade.dll")
	if err := os.WriteFile(modSrc, []byte("reshade-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	registry := NewDefaultRegistry(RegistryOptions{LocalOverrides: map[string]string{"dxgi.dll": modSrc}})
	mgr := NewManager(backupsDir, "", registry)

	plan := planner.Plan{
		PrimaryProxy: planner.PlannedFile{Filename: "dxgi.dll", Provider: planner.ProviderReShade, Role: planner.RolePrimaryProxy},
		DLLOverrides: []planner.DLLOverride{{DLL: "dxgi", Mode: "n,b"}},
	}

	// 1. Initial apply to oldGameDir + oldPrefix.
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "4000",
		GameName:   "Moved Game",
		TargetDir:  oldGameDir,
		PrefixPath: oldPrefix,
		Arch:       inspect.ArchX64,
		Plan:       plan,
	}); err != nil {
		t.Fatalf("initial Apply failed: %v", err)
	}

	// 2. Move prefix while TargetDir stays the same -> old user.reg must revert and new user.reg must be patched.
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "4000",
		GameName:   "Moved Game",
		TargetDir:  oldGameDir,
		PrefixPath: newPrefix,
		Arch:       inspect.ArchX64,
		Plan:       plan,
	}); err != nil {
		t.Fatalf("re-apply with moved prefix failed: %v", err)
	}
	oldRegAfter, _ := os.ReadFile(filepath.Join(oldPrefix, "user.reg"))
	if strings.Contains(string(oldRegAfter), `"dxgi"`) {
		t.Errorf("old prefix user.reg was not reverted after prefix move:\n%s", string(oldRegAfter))
	}
	newRegAfter, _ := os.ReadFile(filepath.Join(newPrefix, "user.reg"))
	if !strings.Contains(string(newRegAfter), `"dxgi"="native,builtin"`) {
		t.Errorf("new prefix user.reg was not patched after prefix move:\n%s", string(newRegAfter))
	}

	// 3. Delete oldGameDir (simulating Steam moving game to another drive) and re-apply to newGameDir.
	if err := os.RemoveAll(oldGameDir); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Apply(t.Context(), Request{
		AppID:      "4000",
		GameName:   "Moved Game",
		TargetDir:  newGameDir,
		PrefixPath: newPrefix,
		Arch:       inspect.ArchX64,
		Plan:       plan,
	}); err != nil {
		t.Fatalf("Apply after deleted old TargetDir failed: %v", err)
	}
	if _, err := os.Stat(oldGameDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("deleted old TargetDir %s was recreated during moved-target restore", oldGameDir)
	}
	if _, err := os.Stat(filepath.Join(newGameDir, "dxgi.dll")); err != nil {
		t.Errorf("expected dxgi.dll deployed in newGameDir: %v", err)
	}
}

func TestApplyAndRestoreArchX86Lifecycle(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "game32")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rs32 := filepath.Join(srcDir, "ReShade32.dll")
	d3d32 := filepath.Join(srcDir, "d3dcompiler_47_x86.dll")
	if err := os.WriteFile(rs32, buildTestPE(false, "reshade32"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d3d32, buildTestPE(false, "d3d32"), 0o644); err != nil {
		t.Fatal(err)
	}

	registry := NewDefaultRegistry(RegistryOptions{
		LocalOverrides: map[string]string{
			"d3d9.dll":           rs32,
			"d3dcompiler_47.dll": d3d32,
		},
	})

	mgr := NewManager(filepath.Join(tmp, "backups"), filepath.Join(tmp, "shaders"), registry)
	cfg := config.DefaultGameConfig("22380")
	cfg.Mods.ReShade = config.ReShadeStandard
	analysis := inspect.Analysis{Arch: inspect.ArchX86, GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX9}}
	plan := planner.Build(cfg, analysis)

	res, err := mgr.Apply(t.Context(), Request{
		AppID:     "22380",
		GameName:  "Fallout New Vegas",
		TargetDir: gameDir,
		Arch:      inspect.ArchX86,
		Analysis:  analysis,
		Plan:      plan,
	})
	if err != nil {
		t.Fatalf("Apply x86 failed: %v", err)
	}
	if !res.Changed {
		t.Errorf("expected res.Changed == true")
	}
	if _, err := os.Stat(filepath.Join(gameDir, "d3d9.dll")); err != nil {
		t.Errorf("expected d3d9.dll deployed for DX9 x86 game: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "d3dcompiler_47.dll")); err != nil {
		t.Errorf("expected d3dcompiler_47.dll deployed for ReShade: %v", err)
	}

	restRes, err := mgr.Restore("22380")
	if err != nil || !restRes.Restored {
		t.Fatalf("Restore x86 = (%+v, %v), want Restored=true", restRes, err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "d3d9.dll")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected d3d9.dll removed after restore, err=%v", err)
	}
}
