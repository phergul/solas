package ui

import (
	"context"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

func syntheticSmokeEntry() GameEntry {
	return GameEntry{
		Game: steam.Game{
			AppID:         "1091500",
			Name:          "Cyberpunk 2077 (Smoke)",
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrefixPath:    "/tmp/solas-smoke/compatdata/1091500/pfx",
			ProtonVersion: "9.0-4",
			LaunchOptions: "solas run -- %command%",
		},
		Analysis: inspect.Analysis{
			InstallDir:    "/tmp/solas-smoke/Cyberpunk 2077",
			PrimaryExe:    "/tmp/solas-smoke/Cyberpunk 2077/bin/x64/Cyberpunk2077.exe",
			PrimaryRelExe: "bin/x64/Cyberpunk2077.exe",
			TargetDir:     "/tmp/solas-smoke/Cyberpunk 2077/bin/x64",
			Arch:          inspect.ArchX64,
			GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX12},
			Engine:        inspect.EngineRED,
			Upscalers:     []inspect.Upscaler{inspect.UpscalerDLSS, inspect.UpscalerFSR31},
			AntiCheat:     []inspect.AntiCheat{inspect.AntiCheatEAC},
		},
		RenoDX: &catalog.RenoDXMatch{
			GameName:  "Cyberpunk 2077",
			AddonName: "renodx-cp2077.addon64",
			Arch:      string(inspect.ArchX64),
			Status:    "Working",
			MatchKind: "exact",
		},
		Configured: true,
		Applied:    true,
	}
}

func smokeActions() Actions {
	return Actions{
		LoadConfig: func(appID string) (config.GameConfig, bool, error) {
			cfg := config.DefaultGameConfig(appID)
			cfg.SetTweak("hdr_mode", "wayland")
			cfg.SetTweak("ntsync", true)
			cfg.Mods.OptiScaler = true
			cfg.Mods.RenoDX = true
			return cfg, true, nil
		},
		SaveConfig:  func(config.GameConfig) error { return nil },
		ResetConfig: func(string) error { return nil },
		PlayGame:    func(string) error { return nil },
		HookCommand: func() string { return "solas run -- %command%" },
		AutoHook: func(entry GameEntry) (steam.HookResult, error) {
			return steam.HookResult{Changed: false, NewOptions: "solas run -- %command%"}, nil
		},
		AutoUnhook: func(entry GameEntry) (steam.HookResult, error) {
			return steam.HookResult{Changed: false, NewOptions: ""}, nil
		},
		ModStatus: func(string) (ModStatus, error) {
			return ModStatus{Applied: false}, nil
		},
		ApplyMods: func(context.Context, GameEntry, config.GameConfig, bool) (ApplyOutcome, error) {
			return ApplyOutcome{Status: ModStatus{Applied: false}, Message: "Smoke mode"}, nil
		},
		RestoreMods: func(context.Context, GameEntry) (ApplyOutcome, error) {
			return ApplyOutcome{Status: ModStatus{Applied: false}, Message: "Smoke mode"}, nil
		},
		LoadPreferences: func() (config.Preferences, error) { return config.Preferences{}, nil },
		SavePreferences: func(config.Preferences) error { return nil },
		LoadCatalog: func() (catalog.Index, error) {
			return catalog.Index{
				RenoDX: []catalog.RenoDXMod{
					{GameName: "Cyberpunk 2077", SteamAppID: "1091500", Addon64: "renodx-cp2077.addon64", Status: "Working"},
					{GameName: "Unreal Engine", Addon64: "renodx-unrealengine.addon64", Generic: true},
					{GameName: "Unity Engine", Addon64: "renodx-unityengine.addon64", Generic: true},
				},
				Luma: []catalog.LumaAsset{
					{Name: "Luma-Prey.zip", GameName: "Prey", Arch: string(inspect.ArchX64)},
				},
				SpecialK: []catalog.Release{
					{Version: "SK_26_5_15"},
				},
				ShaderPacks: []catalog.ShaderPack{
					{ID: "standard-effects", Name: "Standard effects", Description: "Core ReShade shaders and headers", Required: true, EnabledByDefault: true},
					{ID: "sweetfx", Name: "SweetFX", Description: "Classic post-processing shaders", EnabledByDefault: true},
				},
			}, nil
		},
		InspectCache: func() (fetch.CacheSummary, error) { return fetch.CacheSummary{}, nil },
		ClearCache:   func() (int, error) { return 0, nil },
		ShadersDir:   func() string { return "/tmp/solas-smoke/shaders" },
		ListInstalledShaders: func() ([]fetch.InstalledShaderPack, error) {
			return []fetch.InstalledShaderPack{
				{ID: "standard-effects", Name: "Standard effects", Files: []string{"Shaders/ReShade.fxh"}},
			}, nil
		},
		InstallShaderPack: func(context.Context, catalog.ShaderPack, []catalog.ShaderPack) ([]fetch.ShaderInstallResult, error) {
			return nil, nil
		},
		RemoveShaderPack: func(string) (int, error) { return 0, nil },
		UpdateShaderPacks: func(context.Context, []catalog.ShaderPack) (fetch.ShaderUpdateSummary, error) {
			return fetch.ShaderUpdateSummary{}, nil
		},
		OpenPath: func(string) error { return nil },
	}
}
