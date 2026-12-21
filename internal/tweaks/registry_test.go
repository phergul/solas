package tweaks

import "testing"

func TestEmbeddedRegistryValidatesAndDefaults(t *testing.T) {
	reg := Default()
	if reg == nil {
		t.Fatal("Default() returned nil")
	}
	if len(reg.Groups) != 4 {
		t.Fatalf("len(Groups) = %d, want 4", len(reg.Groups))
	}
	if !reg.IsPresetGroup("presets") {
		t.Errorf("expected presets group to have Preset=true")
	}
	if reg.IsPresetGroup("display") || reg.IsPresetGroup("upscaling") || reg.IsPresetGroup("runtime") {
		t.Errorf("expected display, upscaling, and runtime groups to have Preset=false")
	}

	requiredIDs := []string{
		"hdr_mode",
		"wayland_driver",
		"gamescope",
		"gamescope.width",
		"gamescope.height",
		"gamescope.refresh_rate",
		"gamescope.fullscreen",
		"gamescope.hdr",
		"gamescope.vrr",
		"proton_hdr",
		"dxvk_hdr",
		"ntsync",
		"sdl_input",
		"fsr4_upgrade",
		"proton_nvapi",
		"proton_force_nvapi",
		"gamemode",
		"mangohud",
		"lsfg_vk",
	}
	for _, id := range requiredIDs {
		if _, ok := reg.Lookup(id); !ok {
			t.Errorf("embedded registry missing tweak %q", id)
		}
	}

	if reg.ParentID("gamescope.fullscreen") != "gamescope" {
		t.Errorf("ParentID(gamescope.fullscreen) = %q, want gamescope", reg.ParentID("gamescope.fullscreen"))
	}
	if !reg.IsDefaultValue("gamescope.fullscreen", true) {
		t.Errorf("expected gamescope.fullscreen=true to be default")
	}
	if reg.IsDefaultValue("gamescope.fullscreen", false) {
		t.Errorf("expected gamescope.fullscreen=false to be non-default")
	}
	if !reg.IsDefaultValue("hdr_mode", "off") {
		t.Errorf("expected hdr_mode=off to be default")
	}
}

func TestNormalizeValueCoercionAndClamping(t *testing.T) {
	reg := Default()

	// JSON float64 coerces to int and clamps to [Min, Max].
	got, ok := reg.NormalizeValue("gamescope.width", float64(2560))
	if !ok || got != 2560 {
		t.Fatalf("NormalizeValue(gamescope.width, 2560.0) = (%v, %v), want (2560, true)", got, ok)
	}
	clampedHigh, ok := reg.NormalizeValue("gamescope.width", 99999)
	if !ok || clampedHigh != 7680 {
		t.Fatalf("NormalizeValue(gamescope.width, 99999) = (%v, %v), want (7680, true)", clampedHigh, ok)
	}
	clampedLow, ok := reg.NormalizeValue("gamescope.width", -50)
	if !ok || clampedLow != 0 {
		t.Fatalf("NormalizeValue(gamescope.width, -50) = (%v, %v), want (0, true)", clampedLow, ok)
	}

	// Fractional float64 is rejected for int tweaks.
	if _, ok := reg.NormalizeValue("gamescope.width", 1920.5); ok {
		t.Errorf("expected fractional float64 to fail int normalization")
	}
	// Invalid enum value is rejected.
	if _, ok := reg.NormalizeValue("hdr_mode", "invalid"); ok {
		t.Errorf("expected invalid enum value to fail normalization")
	}
	// Wrong type for bool is rejected.
	if _, ok := reg.NormalizeValue("ntsync", "true"); ok {
		t.Errorf("expected string to fail bool normalization")
	}
}

func TestParseRejectsInvalidSchemas(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "unsupported version",
			raw:  `{"version":2,"groups":[],"tweaks":[]}`,
		},
		{
			name: "unknown group reference",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"a","group":"missing","title":"A","kind":"bool"}]}`,
		},
		{
			name: "duplicate tweak id",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"a","group":"g","title":"A","kind":"bool"},{"id":"a","group":"g","title":"A2","kind":"bool"}]}`,
		},
		{
			name: "invalid enum default",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"e","group":"g","title":"E","kind":"enum","default":"bad","options":[{"value":"off","label":"Off"}]}]}`,
		},
		{
			name: "int default out of bounds",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"n","group":"g","title":"N","kind":"int","min":10,"max":20,"default":5}]}`,
		},
		{
			name: "unknown implies target",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"a","group":"g","title":"A","kind":"bool","implies":{"missing":true}}]}`,
		},
		{
			name: "cyclic implies",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"a","group":"g","title":"A","kind":"bool","implies":{"b":true}},{"id":"b","group":"g","title":"B","kind":"bool","implies":{"a":true}}]}`,
		},
		{
			name: "unknown conflict target",
			raw:  `{"version":1,"groups":[{"id":"g","title":"G"}],"tweaks":[{"id":"a","group":"g","title":"A","kind":"bool","conflicts":[{"with":"missing","code":"c","severity":"warning","message":"msg"}]}]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.raw)); err == nil {
				t.Errorf("Parse(%s) succeeded, want error", tc.name)
			}
		})
	}
}
