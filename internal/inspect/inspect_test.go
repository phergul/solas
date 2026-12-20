package inspect

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAnalyzeUnrealEngineGame(t *testing.T) {
	root := t.TempDir()

	// Root bootstrapper stub (small) + real Win64-Shipping binary.
	writePEFile(t, filepath.Join(root, "StellarGame.exe"), true, []string{"kernel32.dll"}, 128*1024)
	shippingExe := filepath.Join(root, "StellarGame", "Binaries", "Win64", "StellarGame-Win64-Shipping.exe")
	writePEFile(t, shippingExe, true, []string{"kernel32.dll", "d3d12.dll", "dxgi.dll"}, 2*1024*1024)

	// UE markers (including IoStore .ucas), upscalers, EAC, and existing mod files.
	writeFile(t, filepath.Join(root, "Engine", "Binaries", "Win64", "CrashReportClient.exe"), []byte("not-a-game"))
	writeFile(t, filepath.Join(root, "StellarGame", "Content", "Paks", "pakchunk0-Windows.ucas"), []byte("ucas"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "nvngx_dlss.dll"), []byte("dlss"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "nvngx_dlssg.dll"), []byte("dlssg"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "amd_fidelityfx_dx12.dll"), []byte("fsr31"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "libxess.dll"), []byte("xess"))
	writeFile(t, filepath.Join(root, "EasyAntiCheat", "EasyAntiCheat_EOS.sys"), []byte("eac"))

	// Existing mod files in target directory (RenoDX + Luma addons).
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "dxgi.dll"), []byte("proxy"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "ReShade.ini"), []byte("[GENERAL]"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "renodx-ue.addon64"), []byte("addon"))
	writeFile(t, filepath.Join(root, "StellarGame", "Binaries", "Win64", "luma-dx12.addon64"), []byte("luma"))

	got, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if got.PrimaryExe != shippingExe {
		t.Errorf("PrimaryExe = %q, want %q", got.PrimaryExe, shippingExe)
	}
	if got.PrimaryRelExe != "StellarGame/Binaries/Win64/StellarGame-Win64-Shipping.exe" {
		t.Errorf("PrimaryRelExe = %q", got.PrimaryRelExe)
	}
	if got.TargetDir != filepath.Dir(shippingExe) {
		t.Errorf("TargetDir = %q, want %q", got.TargetDir, filepath.Dir(shippingExe))
	}
	if got.Arch != ArchX64 {
		t.Errorf("Arch = %q, want %q", got.Arch, ArchX64)
	}
	if got.Engine != EngineUnreal {
		t.Errorf("Engine = %q, want %q", got.Engine, EngineUnreal)
	}
	if !slices.Contains(got.GraphicsAPIs, APIDX12) {
		t.Errorf("GraphicsAPIs = %v, want DX12", got.GraphicsAPIs)
	}
	for _, wantU := range []Upscaler{UpscalerDLSS, UpscalerDLSSG, UpscalerFSR31, UpscalerXeSS} {
		if !slices.Contains(got.Upscalers, wantU) {
			t.Errorf("Upscalers = %v, missing %s", got.Upscalers, wantU)
		}
	}
	if !got.HasAntiCheat() || !slices.Contains(got.AntiCheat, AntiCheatEAC) {
		t.Errorf("AntiCheat = %v, want EasyAntiCheat", got.AntiCheat)
	}
	wantMods := []string{"ReShade.ini", "dxgi.dll", "luma-dx12.addon64", "renodx-ue.addon64"}
	if !slices.Equal(got.ExistingModFiles, wantMods) {
		t.Errorf("ExistingModFiles = %v, want %v", got.ExistingModFiles, wantMods)
	}
}

func TestAnalyzeFSRSplitAndStreamline(t *testing.T) {
	t.Run("FSR 3.0 monolithic vs FSR 3.1+ loader", func(t *testing.T) {
		fsr30Dir := t.TempDir()
		writePEFile(t, filepath.Join(fsr30Dir, "Game30.exe"), true, []string{"d3d12.dll"}, 2*1024*1024)
		writeFile(t, filepath.Join(fsr30Dir, "ffx_fsr3upscaler_x64.dll"), []byte("fsr30"))

		got30, err := Analyze(fsr30Dir)
		if err != nil {
			t.Fatalf("Analyze(fsr30) failed: %v", err)
		}
		if !slices.Equal(got30.Upscalers, []Upscaler{UpscalerFSR3}) {
			t.Errorf("FSR 3.0 Upscalers = %v, want [%s]", got30.Upscalers, UpscalerFSR3)
		}

		fsr31Dir := t.TempDir()
		writePEFile(t, filepath.Join(fsr31Dir, "Game31.exe"), true, []string{"kernel32.dll"}, 2*1024*1024)
		writeFile(t, filepath.Join(fsr31Dir, "amd_fidelityfx_loader_dx12.dll"), []byte("fsr31-loader"))

		got31, err := Analyze(fsr31Dir)
		if err != nil {
			t.Fatalf("Analyze(fsr31) failed: %v", err)
		}
		if !slices.Equal(got31.Upscalers, []Upscaler{UpscalerFSR31}) {
			t.Errorf("FSR 3.1+ Upscalers = %v, want [%s]", got31.Upscalers, UpscalerFSR31)
		}
		if !slices.Contains(got31.GraphicsAPIs, APIDX12) {
			t.Errorf("FSR 3.1+ loader should hint DX12, got %v", got31.GraphicsAPIs)
		}
	})

	t.Run("NVIDIA Streamline DLSS vs Reflex-only", func(t *testing.T) {
		slDLSSDir := t.TempDir()
		writePEFile(t, filepath.Join(slDLSSDir, "StreamlineGame.exe"), true, []string{"d3d12.dll"}, 2*1024*1024)
		writeFile(t, filepath.Join(slDLSSDir, "sl.interposer.dll"), []byte("sl"))
		writeFile(t, filepath.Join(slDLSSDir, "sl.dlss.dll"), []byte("dlss"))
		writeFile(t, filepath.Join(slDLSSDir, "sl.dlss_g.dll"), []byte("dlssg"))
		writeFile(t, filepath.Join(slDLSSDir, "sl.dlss_d.dll"), []byte("dlssd"))

		gotDLSS, err := Analyze(slDLSSDir)
		if err != nil {
			t.Fatalf("Analyze(slDLSS) failed: %v", err)
		}
		if !gotDLSS.HasStreamline {
			t.Errorf("HasStreamline = false, want true")
		}
		want := []Upscaler{UpscalerDLSS, UpscalerDLSSG, UpscalerDLSSD}
		if !slices.Equal(gotDLSS.Upscalers, want) {
			t.Errorf("Streamline Upscalers = %v, want %v", gotDLSS.Upscalers, want)
		}

		slReflexDir := t.TempDir()
		writePEFile(t, filepath.Join(slReflexDir, "ReflexOnly.exe"), true, []string{"d3d11.dll"}, 2*1024*1024)
		writeFile(t, filepath.Join(slReflexDir, "sl.interposer.dll"), []byte("sl"))
		writeFile(t, filepath.Join(slReflexDir, "sl.reflex.dll"), []byte("reflex"))

		gotReflex, err := Analyze(slReflexDir)
		if err != nil {
			t.Fatalf("Analyze(slReflex) failed: %v", err)
		}
		if !gotReflex.HasStreamline {
			t.Errorf("HasStreamline = false, want true")
		}
		if len(gotReflex.Upscalers) != 0 {
			t.Errorf("Reflex-only Streamline should not report upscalers, got %v", gotReflex.Upscalers)
		}
	})
}

func TestAnalyzeUnityAndBattlEye(t *testing.T) {
	root := t.TempDir()

	writePEFile(t, filepath.Join(root, "HollowUnity.exe"), true, []string{"kernel32.dll"}, 512*1024)
	writePEFile(t, filepath.Join(root, "UnityCrashHandler64.exe"), true, []string{"kernel32.dll"}, 1024*1024)
	writePEFile(t, filepath.Join(root, "UnityPlayer.dll"), true, []string{"d3d11.dll", "vulkan-1.dll"}, 0)
	if err := os.MkdirAll(filepath.Join(root, "HollowUnity_Data"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "BattlEye", "BEClient_x64.dll"), []byte("be"))

	got, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if got.PrimaryRelExe != "HollowUnity.exe" {
		t.Errorf("PrimaryRelExe = %q, want HollowUnity.exe", got.PrimaryRelExe)
	}
	if got.Engine != EngineUnity {
		t.Errorf("Engine = %q, want Unity", got.Engine)
	}
	if !slices.Equal(got.GraphicsAPIs, []GraphicsAPI{APIDX11, APIVulkan}) {
		t.Errorf("GraphicsAPIs = %v, want [DX11 Vulkan]", got.GraphicsAPIs)
	}
	if !slices.Equal(got.AntiCheat, []AntiCheat{AntiCheatBattlEye}) {
		t.Errorf("AntiCheat = %v, want [BattlEye]", got.AntiCheat)
	}
}

func TestAnalyzeLegacyDX9AndEACWrapper(t *testing.T) {
	t.Run("x86 DX9", func(t *testing.T) {
		root := t.TempDir()
		writePEFile(t, filepath.Join(root, "ClassicRPG.exe"), false, []string{"d3d9.dll", "user32.dll"}, 2*1024*1024)

		got, err := Analyze(root)
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if got.Arch != ArchX86 {
			t.Errorf("Arch = %q, want x86", got.Arch)
		}
		if !slices.Equal(got.GraphicsAPIs, []GraphicsAPI{APIDX9}) {
			t.Errorf("GraphicsAPIs = %v, want [DX9]", got.GraphicsAPIs)
		}
		if got.HasAntiCheat() {
			t.Errorf("unexpected AntiCheat: %v", got.AntiCheat)
		}
	})

	t.Run("EAC wrapper skipped in favor of real exe", func(t *testing.T) {
		root := t.TempDir()
		writePEFile(t, filepath.Join(root, "Game", "start_protected_game.exe"), true, []string{"kernel32.dll"}, 512*1024)
		writePEFile(t, filepath.Join(root, "Game", "eldenring.exe"), true, []string{"d3d12.dll"}, 6*1024*1024)

		got, err := Analyze(root)
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if got.PrimaryRelExe != "Game/eldenring.exe" {
			t.Errorf("PrimaryRelExe = %q, want Game/eldenring.exe", got.PrimaryRelExe)
		}
		if !slices.Contains(got.AntiCheat, AntiCheatEAC) {
			t.Errorf("AntiCheat = %v, want EasyAntiCheat", got.AntiCheat)
		}
	})
}

func TestAnalyzeNativeLinuxELFAndBatch(t *testing.T) {
	elfDir := t.TempDir()
	elfPath := filepath.Join(elfDir, "valheim.x86_64")
	writeFile(t, elfPath, append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 128)...))
	if err := os.Chmod(elfPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(elfDir, "UnityPlayer.so"), []byte("unity-so"))

	source2Dir := t.TempDir()
	cs2Path := filepath.Join(source2Dir, "game", "bin", "linuxsteamrt64", "cs2")
	writeFile(t, cs2Path, append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 256)...))
	if err := os.Chmod(cs2Path, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(source2Dir, "game", "bin", "linuxsteamrt64", "libengine2.so"), []byte("s2"))

	dxDir := t.TempDir()
	writePEFile(t, filepath.Join(dxDir, "Demo.exe"), true, []string{"d3d11.dll"}, 2*1024*1024)

	results := AnalyzeAll(context.Background(), []string{elfDir, source2Dir, dxDir})
	if len(results) != 3 {
		t.Fatalf("AnalyzeAll returned %d results, want 3", len(results))
	}
	if !results[0].IsNativeLinux || results[0].PrimaryRelExe != "valheim.x86_64" || results[0].Engine != EngineUnity {
		t.Errorf("results[0] = %+v, want native Linux Unity valheim.x86_64", results[0])
	}
	if !results[1].IsNativeLinux || results[1].PrimaryRelExe != "game/bin/linuxsteamrt64/cs2" || results[1].Engine != EngineSource2 {
		t.Errorf("results[1] = %+v, want native Linux Source 2 cs2", results[1])
	}
	if results[2].IsNativeLinux || results[2].Arch != ArchX64 || !slices.Contains(results[2].GraphicsAPIs, APIDX11) {
		t.Errorf("results[2] = %+v, want x64 DX11", results[2])
	}
}

func TestAnalyzeSupportAntiCheatAndNoFalsePositives(t *testing.T) {
	// 1. Anti-cheat inside Support/ must still be detected, while save_data/ and Wwise .pck
	//    must not trigger Unity or Godot false positives.
	root := t.TempDir()
	writePEFile(t, filepath.Join(root, "HaloReach.exe"), true, []string{"d3d11.dll"}, 4*1024*1024)
	writePEFile(t, filepath.Join(root, "Helper.exe"), true, []string{"kernel32.dll"}, 2*1024*1024)
	writeFile(t, filepath.Join(root, "Support", "EasyAntiCheat", "EasyAntiCheat_Setup.exe"), []byte("eac"))
	writeFile(t, filepath.Join(root, "save_data", "profile.dat"), []byte("save"))
	writeFile(t, filepath.Join(root, "Audio", "WwiseSoundbank.pck"), []byte("AKPK-wwise-bank"))

	got, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if !got.HasAntiCheat() || !slices.Contains(got.AntiCheat, AntiCheatEAC) {
		t.Errorf("expected EAC detected under Support/, got %v", got.AntiCheat)
	}
	if got.Engine != EngineUnknown {
		t.Errorf("expected EngineUnknown (no Unity/Godot false positive), got %q", got.Engine)
	}
	if got.PrimaryRelExe != "HaloReach.exe" {
		t.Errorf("PrimaryRelExe = %q, want HaloReach.exe (must not be penalized by 'eac' substring)", got.PrimaryRelExe)
	}

	// 2. Observer.exe must not be penalized by 'server' substring.
	obsDir := t.TempDir()
	writePEFile(t, filepath.Join(obsDir, "Observer.exe"), true, []string{"d3d11.dll"}, 4*1024*1024)
	writePEFile(t, filepath.Join(obsDir, "OtherBin.exe"), true, []string{"kernel32.dll"}, 2*1024*1024)
	obs, err := Analyze(obsDir)
	if err != nil {
		t.Fatalf("Analyze(Observer) failed: %v", err)
	}
	if obs.PrimaryRelExe != "Observer.exe" {
		t.Errorf("PrimaryRelExe = %q, want Observer.exe (must not be penalized by 'server' substring)", obs.PrimaryRelExe)
	}

	// 3. Genuine Godot GDPC .pck must still detect EngineGodot.
	godotDir := t.TempDir()
	writePEFile(t, filepath.Join(godotDir, "MyGodotGame.exe"), true, []string{"vulkan-1.dll"}, 2*1024*1024)
	writeFile(t, filepath.Join(godotDir, "MyGodotGame.pck"), []byte("GDPC\x02\x00\x00\x00"))
	godot, err := Analyze(godotDir)
	if err != nil {
		t.Fatalf("Analyze(Godot) failed: %v", err)
	}
	if godot.Engine != EngineGodot {
		t.Errorf("Engine = %q, want Godot", godot.Engine)
	}
}

func TestAnalyzeEnginesSymlinkAndMalformedPE(t *testing.T) {
	engineCases := []struct {
		name   string
		marker string
		want   Engine
	}{
		{name: "REEngine", marker: "re_chunk_000.pak", want: EngineRE},
		{name: "REDengine", marker: "REDprelauncher.exe", want: EngineRED},
		{name: "Creation", marker: "Data/Skyrim.esm", want: EngineCreation},
		{name: "Source", marker: "bin/tier0.dll", want: EngineSource},
		{name: "Frostbite", marker: "Data/SuperBundleLayout.toc", want: EngineFrostbite},
	}
	for _, tc := range engineCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePEFile(t, filepath.Join(dir, "Game.exe"), true, []string{"d3d12.dll"}, 2*1024*1024)
			writeFile(t, filepath.Join(dir, tc.marker), []byte("marker"))
			got, err := Analyze(dir)
			if err != nil {
				t.Fatalf("Analyze(%s) failed: %v", tc.name, err)
			}
			if got.Engine != tc.want {
				t.Errorf("Engine = %q, want %q", got.Engine, tc.want)
			}
		})
	}

	// Symlinked executable should be inspected transparently.
	symDir := t.TempDir()
	realDir := t.TempDir()
	realExe := filepath.Join(realDir, "RealGame.exe")
	writePEFile(t, realExe, true, []string{"d3d12.dll"}, 2*1024*1024)
	if err := os.Symlink(realExe, filepath.Join(symDir, "LinkGame.exe")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	symGot, err := Analyze(symDir)
	if err != nil {
		t.Fatalf("Analyze(symlink) failed: %v", err)
	}
	if symGot.PrimaryRelExe != "LinkGame.exe" || !slices.Contains(symGot.GraphicsAPIs, APIDX12) {
		t.Errorf("symlinked exe analysis = (%q, %v), want LinkGame.exe + DX12", symGot.PrimaryRelExe, symGot.GraphicsAPIs)
	}

	// Truncated/malformed PE must not panic or fail Analyze.
	badDir := t.TempDir()
	writeFile(t, filepath.Join(badDir, "Corrupt.exe"), []byte("MZ\x90\x00\x03\x00truncated"))
	if _, err := Analyze(badDir); err != nil {
		t.Fatalf("Analyze(malformed PE) returned error: %v", err)
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// writePEFile constructs a minimal valid PE32 (x86) or PE32+ (x64) file with an
// .idata section containing an Import Directory Table referencing imports.
func writePEFile(t *testing.T, path string, is64 bool, imports []string, minSize int) {
	t.Helper()
	data := buildMinimalPE(is64, imports)
	if len(data) < minSize {
		padded := make([]byte, minSize)
		copy(padded, data)
		data = padded
	}
	writeFile(t, path, data)
}

func buildMinimalPE(is64 bool, imports []string) []byte {
	const (
		peOffset      = 0x80
		sectionRVA    = 0x1000
		sectionFile   = 0x200
		sectionSize   = 0x400
		fileTotalSize = sectionFile + sectionSize
	)

	buf := make([]byte, fileTotalSize)

	// DOS header: "MZ" and e_lfanew at 0x3c.
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:], peOffset)

	// PE signature.
	copy(buf[peOffset:], []byte{'P', 'E', 0, 0})

	// COFF File Header (20 bytes) at peOffset+4.
	coff := peOffset + 4
	var (
		machine    uint16
		optHdrSize uint16
		optMagic   uint16
		dataDirOff int
	)
	if is64 {
		machine = 0x8664 // IMAGE_FILE_MACHINE_AMD64
		optHdrSize = 240 // OptionalHeader64 with 16 data directories
		optMagic = 0x20b // PE32+
		dataDirOff = 112
	} else {
		machine = 0x014c // IMAGE_FILE_MACHINE_I386
		optHdrSize = 224 // OptionalHeader32 with 16 data directories
		optMagic = 0x10b // PE32
		dataDirOff = 96
	}

	binary.LittleEndian.PutUint16(buf[coff+0:], machine)
	binary.LittleEndian.PutUint16(buf[coff+2:], 1) // NumberOfSections
	binary.LittleEndian.PutUint16(buf[coff+16:], optHdrSize)
	binary.LittleEndian.PutUint16(buf[coff+18:], 0x0002) // IMAGE_FILE_EXECUTABLE_IMAGE

	// Optional Header at coff+20.
	opt := coff + 20
	binary.LittleEndian.PutUint16(buf[opt+0:], optMagic)
	// NumberOfRvaAndSizes sits right before DataDirectory.
	binary.LittleEndian.PutUint32(buf[opt+dataDirOff-4:], 16)

	// DataDirectory[1] = Import Table (entry size 8 bytes, index 1 -> +8).
	importTableSize := uint32((len(imports) + 1) * 20)
	if len(imports) > 0 {
		binary.LittleEndian.PutUint32(buf[opt+dataDirOff+8:], sectionRVA)
		binary.LittleEndian.PutUint32(buf[opt+dataDirOff+12:], importTableSize)
	}

	// Section Header ".idata" (40 bytes) immediately after Optional Header.
	sec := opt + int(optHdrSize)
	copy(buf[sec+0:], []byte(".idata\x00\x00"))
	binary.LittleEndian.PutUint32(buf[sec+8:], sectionSize)  // VirtualSize
	binary.LittleEndian.PutUint32(buf[sec+12:], sectionRVA)  // VirtualAddress
	binary.LittleEndian.PutUint32(buf[sec+16:], sectionSize) // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[sec+20:], sectionFile) // PointerToRawData
	binary.LittleEndian.PutUint32(buf[sec+36:], 0xc0000040)  // Initialized data | Read | Write

	// Populate IMAGE_IMPORT_DESCRIPTOR entries (20 bytes each) + DLL name strings in .idata.
	nameCursor := int(importTableSize)
	for i, dll := range imports {
		desc := sectionFile + i*20
		nameRVA := uint32(sectionRVA + nameCursor)
		// OriginalFirstThunk = 0, TimeDateStamp = 0, ForwarderChain = 0, Name = nameRVA, FirstThunk = 0
		binary.LittleEndian.PutUint32(buf[desc+12:], nameRVA)
		copy(buf[sectionFile+nameCursor:], dll)
		nameCursor += len(dll) + 1 // null terminator
	}

	return buf
}

func TestAnalyzeMultiExecutableCandidatesAndResolveTarget(t *testing.T) {
	root := t.TempDir()

	// Multi-API game layout (e.g. Vulkan vs DX11 in bin/, plus an x86 DX9 binary in legacy/).
	vkExe := filepath.Join(root, "bin", "bg3.exe")
	dx11Exe := filepath.Join(root, "bin", "bg3_dx11.exe")
	legacyExe := filepath.Join(root, "legacy", "classic_dx9.exe")

	writePEFile(t, vkExe, true, []string{"vulkan-1.dll"}, 12*1024*1024)
	writePEFile(t, dx11Exe, true, []string{"d3d11.dll", "dxgi.dll"}, 8*1024*1024)
	writePEFile(t, legacyExe, false, []string{"d3d9.dll"}, 2*1024*1024)

	// Distinct existing mod files in different directories.
	writeFile(t, filepath.Join(root, "bin", "dxgi.dll"), []byte("proxy"))
	writeFile(t, filepath.Join(root, "legacy", "d3d9.dll"), []byte("dx9-proxy"))

	got, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if len(got.Candidates) != 3 {
		t.Fatalf("len(Candidates) = %d, want 3: %+v", len(got.Candidates), got.Candidates)
	}
	if got.PrimaryRelExe != "bin/bg3.exe" {
		t.Fatalf("default PrimaryRelExe = %q, want bin/bg3.exe", got.PrimaryRelExe)
	}
	if !slices.Equal(got.GraphicsAPIs, []GraphicsAPI{APIVulkan}) {
		t.Errorf("default GraphicsAPIs = %v, want [Vulkan]", got.GraphicsAPIs)
	}

	// Override to DX11 candidate (exact match).
	dx11, ok := got.ResolveTarget("bin/bg3_dx11.exe")
	if !ok {
		t.Fatalf("ResolveTarget(bin/bg3_dx11.exe) returned ok=false")
	}
	if dx11.PrimaryExe != dx11Exe || dx11.PrimaryRelExe != "bin/bg3_dx11.exe" {
		t.Errorf("dx11 Primary = (%q, %q)", dx11.PrimaryExe, dx11.PrimaryRelExe)
	}
	if !slices.Equal(dx11.GraphicsAPIs, []GraphicsAPI{APIDX11}) {
		t.Errorf("dx11 GraphicsAPIs = %v, want [DX11]", dx11.GraphicsAPIs)
	}
	if !slices.Equal(dx11.ExistingModFiles, []string{"dxgi.dll"}) {
		t.Errorf("dx11 ExistingModFiles = %v, want [dxgi.dll]", dx11.ExistingModFiles)
	}

	// Override to legacy x86 candidate in a different TargetDir (case-insensitive match).
	legacy, ok := dx11.ResolveTarget("LEGACY/Classic_DX9.exe")
	if !ok {
		t.Fatalf("ResolveTarget(LEGACY/Classic_DX9.exe) returned ok=false")
	}
	if legacy.Arch != ArchX86 || legacy.TargetDir != filepath.Join(root, "legacy") {
		t.Errorf("legacy = (arch=%q, target=%q)", legacy.Arch, legacy.TargetDir)
	}
	if !slices.Equal(legacy.GraphicsAPIs, []GraphicsAPI{APIDX9}) {
		t.Errorf("legacy GraphicsAPIs = %v, want [DX9]", legacy.GraphicsAPIs)
	}
	if !slices.Equal(legacy.ExistingModFiles, []string{"d3d9.dll"}) {
		t.Errorf("legacy ExistingModFiles = %v, want [d3d9.dll]", legacy.ExistingModFiles)
	}

	// Empty target restores automatic primary candidate (Candidates[0]).
	auto, ok := legacy.ResolveTarget("")
	if !ok || auto.PrimaryRelExe != "bin/bg3.exe" || auto.Arch != ArchX64 {
		t.Errorf("ResolveTarget('') = (%q, %q, ok=%v), want bin/bg3.exe x64", auto.PrimaryRelExe, auto.Arch, ok)
	}

	// Missing target falls back to Candidates[0] and reports ok=false.
	missing, ok := legacy.ResolveTarget("bin/removed.exe")
	if ok {
		t.Errorf("ResolveTarget(missing) returned ok=true, want false")
	}
	if missing.PrimaryRelExe != "bin/bg3.exe" {
		t.Errorf("ResolveTarget(missing) fallback = %q, want bin/bg3.exe", missing.PrimaryRelExe)
	}
}

type countingReaderAt struct {
	data  []byte
	reads int
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	return bytes.NewReader(c.data).ReadAt(p, off)
}

func TestPEChunkCacheBoundaryAndEviction(t *testing.T) {
	totalSize := (peMaxCachedChunks + 4) * peChunkSize
	data := make([]byte, totalSize)

	// Place a NUL-terminated DLL name straddling the 64 KiB boundary.
	boundaryOff := peChunkSize - 5
	copy(data[boundaryOff:], "d3d12core.dll\x00")

	// Place strings in chunk 0 and across > peMaxCachedChunks chunks.
	copy(data[128:], "kernel32.dll\x00")
	copy(data[256:], "dxgi.dll\x00")
	lateOff := (peMaxCachedChunks + 2) * peChunkSize
	copy(data[lateOff+32:], "vulkan-1.dll\x00")

	sections := []*pe.Section{
		{
			VirtualAddress: 0x1000,
			VirtualSize:    uint32(totalSize),
			Size:           uint32(totalSize),
			Offset:         0,
		},
	}

	cra := &countingReaderAt{data: data}
	cache := newPEChunkCache(sections, cra)

	// Multiple strings in chunk 0 must share a single ReadAt call.
	if got := readCStringAtRVA(sections, cache, 0x1000+128); got != "kernel32.dll" {
		t.Fatalf("chunk 0 first string = %q, want kernel32.dll", got)
	}
	if got := readCStringAtRVA(sections, cache, 0x1000+256); got != "dxgi.dll" {
		t.Fatalf("chunk 0 second string = %q, want dxgi.dll", got)
	}
	if cra.reads != 1 {
		t.Fatalf("expected 1 ReadAt for same-chunk strings, got %d", cra.reads)
	}

	// String straddling chunk 0 -> chunk 1 boundary.
	if got := readCStringAtRVA(sections, cache, uint32(0x1000+boundaryOff)); got != "d3d12core.dll" {
		t.Fatalf("boundary string = %q, want d3d12core.dll", got)
	}
	if cra.reads != 2 {
		t.Fatalf("expected 2 ReadAt calls after boundary read, got %d", cra.reads)
	}

	// Touch more than peMaxCachedChunks distinct chunks and verify cache stays bounded.
	for i := range peMaxCachedChunks + 3 {
		_ = cache.getChunk(int64(i))
	}
	if len(cache.chunks) > peMaxCachedChunks {
		t.Fatalf("chunk cache exceeded cap: len=%d max=%d", len(cache.chunks), peMaxCachedChunks)
	}
	if got := readCStringAtRVA(sections, cache, uint32(0x1000+lateOff+32)); got != "vulkan-1.dll" {
		t.Fatalf("late chunk string = %q, want vulkan-1.dll", got)
	}
}
