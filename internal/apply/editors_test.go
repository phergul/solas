package apply

import (
	"strings"
	"testing"
	"time"

	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/planner"
)

func TestPatchINIContentPreservationAndIdempotency(t *testing.T) {
	original := "\xef\xbb\xbf; ReShade user configuration\r\n" +
		"# Keep this comment intact\r\n" +
		"[GENERAL]\r\n" +
		"PresetPath = .\\MyPreset.ini\r\n" +
		"EffectSearchPaths = .\\OldShaders\r\n" +
		"\r\n" +
		"[INPUT]\r\n" +
		"KeyOverlay=36,0,0,0\r\n"

	shaders := fetch.ShadersPaths{
		Root:     "/home/user/.local/share/solas/shaders",
		Shaders:  "/home/user/.local/share/solas/shaders/Shaders",
		Textures: "/home/user/.local/share/solas/shaders/Textures",
	}
	updates := ReShadeINISettings(shaders, true)

	patched, changed := PatchINIContent(original, updates)
	if !changed {
		t.Fatalf("expected changed=true on first patch")
	}

	// BOM and CRLF preserved.
	if !strings.HasPrefix(patched, "\xef\xbb\xbf") {
		t.Errorf("UTF-8 BOM was not preserved")
	}
	if !strings.Contains(patched, "\r\n") || strings.Contains(strings.ReplaceAll(patched, "\r\n", ""), "\n") {
		t.Errorf("CRLF line endings were not preserved consistently: %q", patched)
	}

	// Comments, existing keys, and spacing around '=' preserved.
	for _, want := range []string{
		"; ReShade user configuration\r\n",
		"# Keep this comment intact\r\n",
		"PresetPath = .\\MyPreset.ini\r\n",
		`EffectSearchPaths = .\OldShaders,.\,Z:\home\user\.local\share\solas\shaders\Shaders\**` + "\r\n",
		`TextureSearchPaths=.\,Z:\home\user\.local\share\solas\shaders\Textures\**` + "\r\n",
		"[INPUT]\r\nKeyOverlay=36,0,0,0\r\n",
		"[ADDON]\r\nAddonPath=.\\\r\n",
	} {
		if !strings.Contains(patched, want) {
			t.Errorf("patched INI missing expected substring %q\nfull output:\n%q", want, patched)
		}
	}

	// Blank line between [GENERAL] and [INPUT] preserved (TextureSearchPaths inserted before it).
	if !strings.Contains(patched, "TextureSearchPaths=.\\,Z:\\home\\user\\.local\\share\\solas\\shaders\\Textures\\**\r\n\r\n[INPUT]") {
		t.Errorf("blank separator before [INPUT] was not preserved:\n%q", patched)
	}

	// Second patch with identical settings is strictly idempotent.
	patched2, changed2 := PatchINIContent(patched, updates)
	if changed2 {
		t.Errorf("expected changed=false on second patch")
	}
	if patched2 != patched {
		t.Errorf("second patch mutated content:\ngot:  %q\nwant: %q", patched2, patched)
	}
}

func TestPatchAndRevertUserRegPreservationAndIdempotency(t *testing.T) {
	original := "WINE REGISTRY Version 2\n" +
		";; All keys relative to \\\\User\\\\S-1-5-21-0-0-0-1000\n" +
		"\n" +
		"#arch=win64\n" +
		"\n" +
		"[Software\\\\Wine\\\\DllOverrides] 1700000000\n" +
		"#time=1da123456789abc\n" +
		"\"d3d11\"=\"native,builtin\"\n" +
		"\"dxgi\"=\"builtin\"\n" +
		"\n" +
		"[Software\\\\Wine\\\\Drivers] 1700000001\n" +
		"#time=1da123456789abd\n" +
		"\"Audio\"=\"pulse\"\n"

	overrides := []planner.DLLOverride{
		{DLL: "dxgi", Mode: "n,b"},
		{DLL: "d3dcompiler_47", Mode: "n"},
	}
	fixedTime := time.Unix(1750000000, 0)

	patched, backups, changed := PatchUserRegContent(original, overrides, fixedTime)
	if !changed {
		t.Fatalf("expected changed=true on first user.reg patch")
	}

	if len(backups) != 2 {
		t.Fatalf("len(backups) = %d, want 2", len(backups))
	}
	if backups[0].Key != "dxgi" || !backups[0].Existed || backups[0].PreviousValue != "builtin" || backups[0].AppliedValue != "native,builtin" {
		t.Errorf("unexpected dxgi backup entry: %+v", backups[0])
	}
	if backups[1].Key != "d3dcompiler_47" || backups[1].Existed || backups[1].AppliedValue != "native" {
		t.Errorf("unexpected d3dcompiler_47 backup entry: %+v", backups[1])
	}

	// Verify header, directives, timestamps, and unrelated keys preserved.
	for _, want := range []string{
		"WINE REGISTRY Version 2\n",
		";; All keys relative to \\\\User\\\\S-1-5-21-0-0-0-1000\n",
		"#arch=win64\n",
		"[Software\\\\Wine\\\\DllOverrides] 1700000000\n",
		"#time=1da123456789abc\n",
		"\"d3d11\"=\"native,builtin\"\n",
		"\"dxgi\"=\"native,builtin\"\n",
		"\"d3dcompiler_47\"=\"native\"\n\n[Software\\\\Wine\\\\Drivers] 1700000001\n",
		"\"Audio\"=\"pulse\"\n",
	} {
		if !strings.Contains(patched, want) {
			t.Errorf("patched user.reg missing %q\nfull output:\n%s", want, patched)
		}
	}

	// Idempotent re-patch.
	patched2, _, changed2 := PatchUserRegContent(patched, overrides, fixedTime)
	if changed2 || patched2 != patched {
		t.Errorf("second PatchUserRegContent was not idempotent (changed=%v)", changed2)
	}

	// Simulate Proton writing unrelated registry entries while the game runs.
	duringGameplay := strings.Replace(
		patched,
		"\"d3dcompiler_47\"=\"native\"\n",
		"\"d3dcompiler_47\"=\"native\"\n\"winegstreamer\"=\"disabled\"\n",
		1,
	) + "\n[Software\\\\SomeGame] 1750000099\n\"LastPlayed\"=\"1\"\n"

	reverted, revChanged := RevertUserRegContent(duringGameplay, backups)
	if !revChanged {
		t.Fatalf("expected revChanged=true on revert")
	}

	// dxgi restored to "builtin", d3dcompiler_47 removed, gameplay entries preserved!
	if !strings.Contains(reverted, "\"dxgi\"=\"builtin\"\n") {
		t.Errorf("dxgi was not restored to builtin:\n%s", reverted)
	}
	if strings.Contains(reverted, "d3dcompiler_47") {
		t.Errorf("d3dcompiler_47 should have been removed on revert:\n%s", reverted)
	}
	if !strings.Contains(reverted, "\"winegstreamer\"=\"disabled\"\n") {
		t.Errorf("unrelated runtime key was clobbered:\n%s", reverted)
	}
	if !strings.Contains(reverted, "[Software\\\\SomeGame] 1750000099\n\"LastPlayed\"=\"1\"\n") {
		t.Errorf("unrelated runtime section was clobbered:\n%s", reverted)
	}

	// Idempotent second revert.
	reverted2, revChanged2 := RevertUserRegContent(reverted, backups)
	if revChanged2 || reverted2 != reverted {
		t.Errorf("second RevertUserRegContent was not idempotent (changed=%v)", revChanged2)
	}
}

func TestPatchUserRegCreatesSectionWhenMissing(t *testing.T) {
	original := "WINE REGISTRY Version 2\n\n#arch=win64\n\n[Software\\\\Wine\\\\Drivers] 1700000001\n\"Audio\"=\"pulse\"\n"
	overrides := []planner.DLLOverride{{DLL: "dxgi", Mode: "n,b"}}

	patched, backups, changed := PatchUserRegContent(original, overrides, time.Unix(1750000000, 0))
	if !changed {
		t.Fatalf("expected changed=true")
	}
	if !strings.Contains(patched, "[Software\\\\Wine\\\\DllOverrides] 1750000000\n\"dxgi\"=\"native,builtin\"\n") {
		t.Errorf("missing appended DllOverrides section:\n%s", patched)
	}
	if len(backups) != 1 || backups[0].Existed {
		t.Errorf("unexpected backups: %+v", backups)
	}

	reverted, revChanged := RevertUserRegContent(patched, backups)
	if !revChanged {
		t.Fatalf("expected revert change")
	}
	if strings.Contains(reverted, "\"dxgi\"") {
		t.Errorf("dxgi should have been removed:\n%s", reverted)
	}
}

func TestOptiScalerINISettingsSurgicalPatchAndIdempotency(t *testing.T) {
	original := "; OptiScaler user configuration\n" +
		"[Menu]\n" +
		"ShortcutKey=45\n" +
		"\n" +
		"[Upscalers]\n" +
		"Dx12Upscaler = fsr31\n" +
		"Dx11Upscaler = xess\n" +
		"VulkanUpscaler = fsr22\n" +
		"\n" +
		"[Spoofing]\n" +
		"Dxgi=auto\n" +
		"\n" +
		"[Plugins]\n" +
		"; Keep ReShade plugin setting\n" +
		"LoadReshade = false\n"

	// Patch LoadReshade=true while preserving user's in-game [Upscalers] and [Spoofing] settings untouched.
	settings1 := OptiScalerINISettings(true)
	patched1, changed1 := PatchINIContent(original, settings1)
	if !changed1 {
		t.Fatalf("expected changed=true on first OptiScaler.ini patch")
	}
	for _, want := range []string{
		"; OptiScaler user configuration\n",
		"[Menu]\nShortcutKey=45\n",
		"Dx12Upscaler = fsr31\n",
		"Dx11Upscaler = xess\n",
		"VulkanUpscaler = fsr22\n",
		"Dxgi=auto\n",
		"; Keep ReShade plugin setting\n",
		"LoadReshade = true\n",
	} {
		if !strings.Contains(patched1, want) {
			t.Errorf("patched OptiScaler.ini missing %q:\n%s", want, patched1)
		}
	}

	// Re-applying identical settings is strictly idempotent.
	patched1Again, changedAgain := PatchINIContent(patched1, settings1)
	if changedAgain || patched1Again != patched1 {
		t.Errorf("second OptiScaler.ini patch was not idempotent (changed=%v)", changedAgain)
	}

	// Transition to LoadReshade=false cleanly updates [Plugins] without touching [Upscalers].
	settings2 := OptiScalerINISettings(false)
	patched2, changed2 := PatchINIContent(patched1, settings2)
	if !changed2 {
		t.Fatalf("expected changed=true when disabling LoadReshade")
	}
	for _, want := range []string{
		"Dx12Upscaler = fsr31\n",
		"Dx11Upscaler = xess\n",
		"VulkanUpscaler = fsr22\n",
		"LoadReshade = false\n",
		"ShortcutKey=45\n",
	} {
		if !strings.Contains(patched2, want) {
			t.Errorf("transitioned OptiScaler.ini missing %q:\n%s", want, patched2)
		}
	}
}

func TestPatchINIContentPreservesInlineComments(t *testing.T) {
	original := "[Plugins]\nLoadReshade = false  ; toggle reshade chaining\n"
	patched, changed := PatchINIContent(original, OptiScalerINISettings(true))
	if !changed {
		t.Fatalf("expected changed=true")
	}
	want := "[Plugins]\nLoadReshade = true  ; toggle reshade chaining\n"
	if patched != want {
		t.Fatalf("patched = %q, want %q", patched, want)
	}
	patched2, changed2 := PatchINIContent(patched, OptiScalerINISettings(true))
	if changed2 || patched2 != patched {
		t.Fatalf("expected idempotent re-patch with inline comment (changed=%v, got=%q)", changed2, patched2)
	}
}

func TestPatchUserRegStarPrefixAndCRLF(t *testing.T) {
	original := "WINE REGISTRY Version 2\r\n\r\n[Software\\\\Wine\\\\DllOverrides] 1700000000\r\n\"*dxgi\"=\"builtin\"\r\n"
	overrides := []planner.DLLOverride{{DLL: "dxgi", Mode: "n,b"}}
	patched, backups, changed := PatchUserRegContent(original, overrides, time.Unix(1700000100, 0))
	if !changed {
		t.Fatalf("expected changed=true for *dxgi override update")
	}
	if !strings.Contains(patched, "\r\n") {
		t.Errorf("expected CRLF line endings preserved, got %q", patched)
	}
	if !strings.Contains(patched, "\"*dxgi\"=\"native,builtin\"\r\n") {
		t.Errorf("expected *dxgi updated to native,builtin, got:\n%s", patched)
	}
	if len(backups) != 1 || !backups[0].Existed || backups[0].PreviousValue != "builtin" {
		t.Fatalf("unexpected backups: %+v", backups)
	}

	reverted, revChanged := RevertUserRegContent(patched, backups)
	if !revChanged || reverted != original {
		t.Fatalf("RevertUserRegContent mismatch (changed=%v):\ngot:\n%q\nwant:\n%q", revChanged, reverted, original)
	}
}

func TestPatchINIContentIgnoresWhitespaceOnlySectionHeader(t *testing.T) {
	if sec, ok := parseINISectionHeader("[   ]"); ok || sec != "" {
		t.Fatalf("parseINISectionHeader(\"[   ]\") = (%q, %v), want (\"\", false)", sec, ok)
	}
	if sec, ok := parseINISectionHeader("[\t ] ; comment"); ok || sec != "" {
		t.Fatalf("parseINISectionHeader(\"[\\t ] ; comment\") = (%q, %v), want (\"\", false)", sec, ok)
	}

	original := "[Plugins]\n[   ]\nLoadReshade = false\n"
	patched, changed := PatchINIContent(original, OptiScalerINISettings(true))
	if !changed {
		t.Fatalf("expected changed=true")
	}
	want := "[Plugins]\n[   ]\nLoadReshade = true\n"
	if patched != want {
		t.Fatalf("patched = %q, want %q", patched, want)
	}
}
