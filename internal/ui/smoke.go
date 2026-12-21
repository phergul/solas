package ui

import (
	"context"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/steam"
)

func syntheticSmokeEntry() GameEntry {
	for _, e := range syntheticSmokeEntries() {
		if e.Game.AppID == "1091500" {
			return e
		}
	}
	return syntheticSmokeEntries()[0]
}

func syntheticSmokeEntries() []GameEntry {
	const (
		smokeSteamRoot       = "/tmp/solas-smoke/steam"
		smokeLocalConfigPath = "/tmp/solas-smoke/steam/userdata/1/config/localconfig.vdf"
	)
	return []GameEntry{
		{
			Game: steam.Game{
				AppID:           "1086940",
				Name:            "Baldur's Gate 3",
				InstallDir:      "/tmp/solas-smoke/Baldurs Gate 3",
				PrefixPath:      "/tmp/solas-smoke/compatdata/1086940/pfx",
				SteamRoot:       smokeSteamRoot,
				LocalConfigPath: smokeLocalConfigPath,
				ProtonVersion:   "9.0-4",
			},
			Analysis: inspect.Analysis{
				InstallDir:    "/tmp/solas-smoke/Baldurs Gate 3",
				PrimaryExe:    "/tmp/solas-smoke/Baldurs Gate 3/bin/bg3_dx11.exe",
				PrimaryRelExe: "bin/bg3_dx11.exe",
				TargetDir:     "/tmp/solas-smoke/Baldurs Gate 3/bin",
				Arch:          inspect.ArchX64,
				GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX11, inspect.APIVulkan},
				Upscalers:     []inspect.Upscaler{inspect.UpscalerDLSS, inspect.UpscalerFSR2},
			},
			RenoDX: &catalog.RenoDXMatch{
				GameName:  "Baldur's Gate 3",
				AddonName: "renodx-bg3.addon64",
				Arch:      string(inspect.ArchX64),
				Status:    "Working",
				MatchKind: "exact",
			},
		},
		{
			Game: steam.Game{
				AppID:           "1091500",
				Name:            "Cyberpunk 2077",
				InstallDir:      "/tmp/solas-smoke/Cyberpunk 2077",
				PrefixPath:      "/tmp/solas-smoke/compatdata/1091500/pfx",
				SteamRoot:       smokeSteamRoot,
				LocalConfigPath: smokeLocalConfigPath,
				ProtonVersion:   "9.0-4",
				LaunchOptions:   "solas run -- %command%",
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
		},
		{
			Game: steam.Game{
				AppID:           "1245620",
				Name:            "ELDEN RING",
				InstallDir:      "/tmp/solas-smoke/ELDEN RING",
				PrefixPath:      "/tmp/solas-smoke/compatdata/1245620/pfx",
				SteamRoot:       smokeSteamRoot,
				LocalConfigPath: smokeLocalConfigPath,
				ProtonVersion:   "Proton Experimental",
				LaunchOptions:   "gamemoderun mangohud %command% -skipintro",
			},
			Analysis: inspect.Analysis{
				InstallDir:    "/tmp/solas-smoke/ELDEN RING",
				PrimaryExe:    "/tmp/solas-smoke/ELDEN RING/Game/eldenring.exe",
				PrimaryRelExe: "Game/eldenring.exe",
				TargetDir:     "/tmp/solas-smoke/ELDEN RING/Game",
				Arch:          inspect.ArchX64,
				GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX12},
				Upscalers:     []inspect.Upscaler{inspect.UpscalerDLSS},
				AntiCheat:     []inspect.AntiCheat{inspect.AntiCheatEAC},
				Candidates: []inspect.ExecutableCandidate{
					{
						Path:         "/tmp/solas-smoke/ELDEN RING/Game/eldenring.exe",
						RelPath:      "Game/eldenring.exe",
						TargetDir:    "/tmp/solas-smoke/ELDEN RING/Game",
						Arch:         inspect.ArchX64,
						GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
						Score:        100,
					},
					{
						Path:         "/tmp/solas-smoke/ELDEN RING/Game/start_protected_game.exe",
						RelPath:      "Game/start_protected_game.exe",
						TargetDir:    "/tmp/solas-smoke/ELDEN RING/Game",
						Arch:         inspect.ArchX64,
						GraphicsAPIs: []inspect.GraphicsAPI{inspect.APIDX12},
						Score:        40,
					},
				},
			},
			RenoDX: &catalog.RenoDXMatch{
				GameName:  "ELDEN RING",
				AddonName: "renodx-eldenring.addon64",
				Arch:      string(inspect.ArchX64),
				Status:    "Working",
				MatchKind: "exact",
			},
			Configured: true,
			Applied:    false,
		},
		{
			Game: steam.Game{
				AppID:           "1145350",
				Name:            "Hades II",
				InstallDir:      "/tmp/solas-smoke/Hades II",
				PrefixPath:      "/tmp/solas-smoke/compatdata/1145350/pfx",
				SteamRoot:       smokeSteamRoot,
				LocalConfigPath: smokeLocalConfigPath,
				ProtonVersion:   "9.0-4",
			},
			Analysis: inspect.Analysis{
				InstallDir:    "/tmp/solas-smoke/Hades II",
				PrimaryExe:    "/tmp/solas-smoke/Hades II/Ship/Hades2.exe",
				PrimaryRelExe: "Ship/Hades2.exe",
				TargetDir:     "/tmp/solas-smoke/Hades II/Ship",
				Arch:          inspect.ArchX64,
				GraphicsAPIs:  []inspect.GraphicsAPI{inspect.APIDX11},
			},
		},
		{
			Game: steam.Game{
				AppID:           "480490",
				Name:            "Prey",
				InstallDir:      "/tmp/solas-smoke/Prey",
				PrefixPath:      "/tmp/solas-smoke/compatdata/480490/pfx",
				SteamRoot:       smokeSteamRoot,
				LocalConfigPath: smokeLocalConfigPath,
				ProtonVersion:   "9.0-4",
				LaunchOptions:   "solas run -- %command%",
			},
			Analysis: inspect.Analysis{
				InstallDir:       "/tmp/solas-smoke/Prey",
				PrimaryExe:       "/tmp/solas-smoke/Prey/Binaries/Danielle/x64/Release/Prey.exe",
				PrimaryRelExe:    "Binaries/Danielle/x64/Release/Prey.exe",
				TargetDir:        "/tmp/solas-smoke/Prey/Binaries/Danielle/x64/Release",
				Arch:             inspect.ArchX64,
				GraphicsAPIs:     []inspect.GraphicsAPI{inspect.APIDX11},
				ExistingModFiles: []string{"dxgi.dll"},
			},
			Luma: &catalog.LumaMatch{
				GameName:  "Prey",
				AssetName: "Luma-Prey.zip",
				Arch:      string(inspect.ArchX64),
				MatchKind: "exact",
			},
			Configured:   true,
			Applied:      true,
			Drifted:      true,
			DriftSummary: "dxgi.dll modified (SHA256 mismatch)",
		},
	}
}

func smokeActions() Actions {
	return Actions{
		LogPath: "/tmp/solas-smoke/solas.log",
		LoadConfig: func(appID string) (config.GameConfig, bool, error) {
			switch appID {
			case "1091500":
				cfg := config.DefaultGameConfig(appID)
				cfg.SetTweak("hdr_mode", "wayland")
				cfg.SetTweak("ntsync", true)
				cfg.Mods.OptiScaler = true
				cfg.Mods.RenoDX = true
				return cfg, true, nil
			case "1245620":
				cfg := config.DefaultGameConfig(appID)
				cfg.SetTweak("hdr_mode", "gamescope")
				cfg.SetTweak("gamescope", true)
				cfg.SetTweak("gamescope.width", 2560)
				cfg.SetTweak("gamescope.height", 1440)
				cfg.SetTweak("gamescope.refresh_rate", 144)
				cfg.SetTweak("gamescope.vrr", true)
				cfg.SetTweak("ntsync", true)
				cfg.SetTweak("mangohud", true)
				cfg.TargetExe = "Game/eldenring.exe"
				cfg.Mods.OptiScaler = true
				cfg.Mods.AltProxyFallback = true
				cfg.Mods.RenoDX = true
				cfg.Mods.RenoDXAddon = "renodx-eldenring-custom.addon64"
				cfg.ExtraEnv = map[string]string{
					"PROTON_ENABLE_NVAPI": "1",
					"VKD3D_CONFIG":        "dxr",
				}
				cfg.ExtraArgs = []string{"-skipintro", "-nologo"}
				return cfg, true, nil
			case "480490":
				cfg := config.DefaultGameConfig(appID)
				cfg.SetTweak("hdr_mode", "wayland")
				cfg.Mods.Luma = true
				return cfg, true, nil
			default:
				return config.DefaultGameConfig(appID), false, nil
			}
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
		ModStatus: func(appID string) (ModStatus, error) {
			switch appID {
			case "1091500":
				return ModStatus{
					Applied:   true,
					TargetDir: "/tmp/solas-smoke/Cyberpunk 2077/bin/x64",
					Files:     []string{"dxgi.dll", "ReShade64.dll", "renodx-cp2077.addon64"},
				}, nil
			case "480490":
				return ModStatus{
					Applied:      true,
					TargetDir:    "/tmp/solas-smoke/Prey/Binaries/Danielle/x64/Release",
					Files:        []string{"dxgi.dll", "Luma-Prey.addon64"},
					Drifted:      true,
					DriftSummary: "dxgi.dll modified (SHA256 mismatch)",
				}, nil
			default:
				return ModStatus{Applied: false}, nil
			}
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
					{GameName: "ELDEN RING", SteamAppID: "1245620", Addon64: "renodx-eldenring.addon64", Status: "Working"},
					{GameName: "Baldur's Gate 3", SteamAppID: "1086940", Addon64: "renodx-bg3.addon64", Status: "Working"},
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
					{ID: "standard-effects", Name: "Standard effects", Description: "Core ReShade shaders and headers", DownloadURL: "https://example.invalid/standard-effects.zip", Required: true, EnabledByDefault: true},
					{ID: "sweetfx", Name: "SweetFX", Description: "Classic post-processing shaders", DownloadURL: "https://example.invalid/sweetfx.zip", EnabledByDefault: true},
					{ID: "quint", Name: "qUINT by Marty McFly", Description: "Modern lighting, bloom, and ambient occlusion shaders", DownloadURL: "https://example.invalid/quint.zip"},
				},
			}, nil
		},
		InspectCache: func() (fetch.CacheSummary, error) {
			now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
			return fetch.CacheSummary{
				Dir: "/tmp/solas-smoke/cache/downloads",
				Files: []fetch.CachedFile{
					{
						Name:    "ReShade_Setup_6.4.1_Addon.exe",
						Path:    "/tmp/solas-smoke/cache/downloads/ReShade_Setup_6.4.1_Addon.exe",
						Size:    4_820_992,
						ModTime: now,
						Kind:    "ReShade",
						Version: "6.4.1",
					},
					{
						Name:    "OptiScaler_v0.7.7-pre8.7z",
						Path:    "/tmp/solas-smoke/cache/downloads/OptiScaler_v0.7.7-pre8.7z",
						Size:    18_432_000,
						ModTime: now,
						Kind:    "OptiScaler",
						Version: "0.7.7-pre8",
					},
				},
				TotalBytes:         23_252_992,
				ReShadeVersions:    []string{"6.4.1"},
				OptiScalerVersions: []string{"0.7.7-pre8"},
			}, nil
		},
		DeleteCacheFile: func(string) error { return nil },
		ClearCache:      func() (int, error) { return 0, nil },
		ShadersDir:      func() string { return "/tmp/solas-smoke/shaders" },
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
