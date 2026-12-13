package catalog

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phergul/solas/internal/inspect"
)

const sampleRenoDXModsMD = `# RenoDX Mods

## Games

| Name | Maintainer | Snapshot | Status | Notes |
| :--- | :--- | :--- | :--- | :--- |
| [**Cyberpunk 2077**](https://store.steampowered.com/app/1091500/Cyberpunk_2077/) | clshortfuse | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-cp2077.addon64) | Working | Use native HDR setting |
| NieR: Automata | ShortFuse | [64-bit](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-nierautomata.addon64) | Working | Requires DX11 |
| Metal Gear Solid Delta: Snake Eater | Musawir | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-mgsdelta.addon64) | Beta | UE5 |
| Witcher III: Wild Hunt | Pumbo | ` + "`renodx-witcher3.addon64`" + ` | Working | Next-Gen DX12 |
| Control (DX12) | clshortfuse | [Download](https://clshortfuse.github.io/renodx/renodx-control.addon64) | Working | Set HDR on |
| Final Fantasy VII Remake | Voosh | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-ff7remake.addon64) | Working | |
| Baldurs Gate 3 | clshortfuse | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-bg3.addon64) | Working | |
| Ori and the Will of the Wisps | Marat | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-oriwotw.addon64) | Working | |
| BioShock / BioShock Remastered | Lilium | [32-bit](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-bioshock.addon32)<br>[64-bit](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-bioshockremastered.addon64) | Working | Both DX9 & DX11 |
| DOOM Eternal | Voosh | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-doometernal.addon64) | Working | Vulkan |
| Hollow Knight: Silksong | Team | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-silksong.addon64) | Working | |
| Resident Evil 3 | Praydog | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-re3.addon64) | Working | |
| Unreleased Nexus Only | Someone | [Nexus](https://www.nexusmods.com/example/mods/1) | WIP | No direct addon |

## Generic Mods

| Game | Maintainer | Download | Notes |
| --- | --- | --- | --- |
| Unreal Engine 4/5 | clshortfuse | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-unrealengine.addon64) | Generic UE |
| Unity Engine | clshortfuse | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-unity.addon64) | Generic Unity |
`

const sampleSnapshotJSON = `{
  "tag_name": "snapshot",
  "published_at": "2026-06-01T12:00:00Z",
  "assets": [
    {
      "name": "renodx-cp2077.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-cp2077.addon64",
      "size": 1543210,
      "updated_at": "2026-06-01T11:55:00Z",
      "digest": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    },
    {
      "name": "renodx-witcher3.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-witcher3.addon64",
      "size": 987654,
      "updated_at": "2026-06-01T11:55:00Z",
      "digest": "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
    },
    {
      "name": "renodx-clairobscur_expedition33.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-clairobscur_expedition33.addon64",
      "size": 1200000
    },
    {
      "name": "renodx-hades2.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-hades2.addon64",
      "size": 1100000
    },
    {
      "name": "renodx-stalker2heartofchornobyl.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-stalker2heartofchornobyl.addon64",
      "size": 1300000
    },
    {
      "name": "renodx-bioshock.addon32",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-bioshock.addon32",
      "size": 800000
    },
    {
      "name": "renodx-bioshockremastered.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-bioshockremastered.addon64",
      "size": 850000
    },
    {
      "name": "renodx-unrealengine.addon64",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-unrealengine.addon64",
      "size": 900000
    },
    {
      "name": "README.txt",
      "browser_download_url": "https://github.com/clshortfuse/renodx/releases/download/snapshot/README.txt",
      "size": 123
    }
  ]
}`

func TestParseRenoDXModsMarkdownAndSnapshotJSON(t *testing.T) {
	mods := ParseRenoDXModsMarkdown(sampleRenoDXModsMD)
	if len(mods) != 14 {
		t.Fatalf("expected 14 parsed mods (12 games + 2 generic, skipping nexus-only), got %d: %+v", len(mods), mods)
	}

	// Verify Cyberpunk row extracted SteamAppID, addon64, URL, maintainer, status, notes.
	cp := mods[0]
	if cp.GameName != "Cyberpunk 2077" || cp.SteamAppID != "1091500" || cp.Addon64 != "renodx-cp2077.addon64" {
		t.Errorf("unexpected Cyberpunk entry: %+v", cp)
	}
	if cp.Maintainer != "clshortfuse" || cp.Status != "Working" || cp.Notes != "Use native HDR setting" || cp.Generic {
		t.Errorf("unexpected Cyberpunk metadata: %+v", cp)
	}

	// Verify backtick-only Witcher row captured Addon64 without URL.
	var witcher RenoDXMod
	for _, m := range mods {
		if m.Addon64 == "renodx-witcher3.addon64" {
			witcher = m
			break
		}
	}
	if witcher.GameName != "Witcher III: Wild Hunt" || witcher.Addon64URL != "" {
		t.Errorf("unexpected Witcher entry: %+v", witcher)
	}

	// Verify dual-arch BioShock row parsed both .addon32 and .addon64.
	var bio RenoDXMod
	for _, m := range mods {
		if m.Addon32 == "renodx-bioshock.addon32" {
			bio = m
			break
		}
	}
	if bio.Addon64 != "renodx-bioshockremastered.addon64" || bio.Addon32URL == "" || bio.Addon64URL == "" {
		t.Errorf("unexpected BioShock dual-arch entry: %+v", bio)
	}

	// Verify generic section entries are flagged Generic=true.
	genericCount := 0
	for _, m := range mods {
		if m.Generic {
			genericCount++
		}
	}
	if genericCount != 2 {
		t.Errorf("expected 2 generic mods, got %d", genericCount)
	}

	// Verify snapshot JSON parsing filters non-addon assets and extracts SHA256 digests.
	assets, err := ParseRenoDXSnapshotJSON([]byte(sampleSnapshotJSON))
	if err != nil {
		t.Fatalf("ParseRenoDXSnapshotJSON failed: %v", err)
	}
	if len(assets) != 8 {
		t.Fatalf("expected 8 addon assets (README.txt skipped), got %d", len(assets))
	}

	idx := Index{
		RenoDX:       mods,
		RenoDXAssets: assets,
	}

	// ResolveRenoDXAddon resolves backtick-only witcher3 from snapshot with SHA256.
	resolved, ok := idx.ResolveRenoDXAddon("renodx-witcher3.addon64")
	if !ok {
		t.Fatalf("expected ResolveRenoDXAddon(renodx-witcher3.addon64) to succeed")
	}
	if resolved.DownloadURL == "" || resolved.SHA256 != "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210" {
		t.Errorf("unexpected resolved witcher3 asset: %+v", resolved)
	}
}

func TestMatchRenoDXEdgeCases(t *testing.T) {
	mods := ParseRenoDXModsMarkdown(sampleRenoDXModsMD)
	assets, err := ParseRenoDXSnapshotJSON([]byte(sampleSnapshotJSON))
	if err != nil {
		t.Fatalf("ParseRenoDXSnapshotJSON failed: %v", err)
	}
	idx := Index{
		RenoDX:       mods,
		RenoDXAssets: assets,
	}

	tests := []struct {
		name      string
		appID     string
		gameName  string
		arch      inspect.Arch
		wantOK    bool
		wantAddon string
		wantSHA   string
		wantURL   bool
	}{
		{
			name:      "Steam AppID match with snapshot SHA256 enrichment",
			appID:     "1091500",
			gameName:  "Cyberpunk 2077 (Renamed)",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-cp2077.addon64",
			wantSHA:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			wantURL:   true,
		},
		{
			name:      "Trademark and missing space after colon (NieR:Automata)",
			gameName:  "NieR:Automata™",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-nierautomata.addon64",
			wantURL:   true,
		},
		{
			name:      "Greek Delta folding (Metal Gear Solid Delta)",
			gameName:  "METAL GEAR SOLID Δ: SNAKE EATER",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-mgsdelta.addon64",
			wantURL:   true,
		},
		{
			name:      "Leading The + Registered sign + Roman numeral + snapshot URL backfill",
			gameName:  "The Witcher® 3: Wild Hunt",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-witcher3.addon64",
			wantSHA:   "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
			wantURL:   true,
		},
		{
			name:      "Edition suffix stripping (Control Ultimate Edition -> Control (DX12))",
			gameName:  "Control Ultimate Edition",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-control.addon64",
			wantURL:   true,
		},
		{
			name:      "Intergrade suffix stripping (FINAL FANTASY VII REMAKE INTERGRADE)",
			gameName:  "FINAL FANTASY VII REMAKE INTERGRADE",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-ff7remake.addon64",
			wantURL:   true,
		},
		{
			name:      "Apostrophe stripping (Baldur's Gate 3)",
			gameName:  "Baldur's Gate 3",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-bg3.addon64",
			wantURL:   true,
		},
		{
			name:      "Ampersand to and equivalence",
			gameName:  "Ori & the Will of the Wisps",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-oriwotw.addon64",
			wantURL:   true,
		},
		{
			name:      "32-bit game picks .addon32 from dual-arch entry",
			gameName:  "BioShock™",
			arch:      inspect.ArchX86,
			wantOK:    true,
			wantAddon: "renodx-bioshock.addon32",
			wantURL:   true,
		},
		{
			name:      "64-bit remaster picks .addon64 from dual-arch entry",
			gameName:  "BioShock™ Remastered",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-bioshockremastered.addon64",
			wantURL:   true,
		},
		{
			name:     "x86 game must NOT match x64-only addon",
			gameName: "NieR:Automata",
			arch:     inspect.ArchX86,
			wantOK:   false,
		},
		{
			name:      "Snapshot-only compact slug match with underscores (Clair Obscur)",
			gameName:  "Clair Obscur: Expedition 33",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-clairobscur_expedition33.addon64",
			wantURL:   true,
		},
		{
			name:      "Snapshot-only Roman numeral slug match (Hades II -> hades2)",
			gameName:  "Hades II",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-hades2.addon64",
			wantURL:   true,
		},
		{
			name:      "Snapshot-only dotted acronym slug match (S.T.A.L.K.E.R. 2)",
			gameName:  "S.T.A.L.K.E.R. 2: Heart of Chornobyl",
			arch:      inspect.ArchX64,
			wantOK:    true,
			wantAddon: "renodx-stalker2heartofchornobyl.addon64",
			wantURL:   true,
		},
		{
			name:     "False-positive guard: Hades must NOT match Hades II",
			gameName: "Hades",
			arch:     inspect.ArchX64,
			wantOK:   false,
		},
		{
			name:     "False-positive guard: DOOM must NOT match DOOM Eternal",
			gameName: "DOOM",
			arch:     inspect.ArchX64,
			wantOK:   false,
		},
		{
			name:     "False-positive guard: Hollow Knight must NOT match Silksong",
			gameName: "Hollow Knight",
			arch:     inspect.ArchX64,
			wantOK:   false,
		},
		{
			name:     "False-positive guard: Resident Evil 2 must NOT match Resident Evil 3",
			gameName: "Resident Evil 2",
			arch:     inspect.ArchX64,
			wantOK:   false,
		},
		{
			name:     "Generic engine entry must NOT match generic query",
			gameName: "Unreal Engine",
			arch:     inspect.ArchX64,
			wantOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := idx.MatchRenoDX(tc.appID, tc.gameName, tc.arch)
			if ok != tc.wantOK {
				t.Fatalf("MatchRenoDX(%q, %q, %q) ok = %v (got %+v), want %v", tc.appID, tc.gameName, tc.arch, ok, got, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if got.AddonName != tc.wantAddon {
				t.Errorf("AddonName = %q, want %q", got.AddonName, tc.wantAddon)
			}
			if tc.wantURL && got.DownloadURL == "" {
				t.Errorf("expected non-empty DownloadURL for %s", got.AddonName)
			}
			if tc.wantSHA != "" && got.SHA256 != tc.wantSHA {
				t.Errorf("SHA256 = %q, want %q", got.SHA256, tc.wantSHA)
			}
		})
	}
}

func TestLoadOrRefreshRenoDXOfflineFallback(t *testing.T) {
	var hits atomic.Int32
	offline := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if offline {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/reshade":
			_, _ = w.Write([]byte(`[{"name":"v6.5.0"}]`))
		case "/optiscaler":
			_, _ = w.Write([]byte(`[]`))
		case "/renodx-mods":
			_, _ = w.Write([]byte(sampleRenoDXModsMD))
		case "/renodx-snapshot":
			_, _ = w.Write([]byte(sampleSnapshotJSON))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "catalog.json")
	client := NewClient(cachePath)
	client.HTTPClient = srv.Client()
	client.ReShadeTagsURL = srv.URL + "/reshade"
	client.OptiScalerReleasesURL = srv.URL + "/optiscaler"
	client.RenoDXModsURL = srv.URL + "/renodx-mods"
	client.RenoDXSnapshotURL = srv.URL + "/renodx-snapshot"

	// 1. Initial load fetches and caches RenoDX data.
	idx1, err := client.LoadOrRefreshRenoDX(t.Context())
	if err != nil {
		t.Fatalf("initial LoadOrRefreshRenoDX failed: %v", err)
	}
	if !idx1.HasRenoDXData() {
		t.Fatalf("expected RenoDX data after initial refresh")
	}
	hitsAfterFirst := hits.Load()

	// 2. Fresh cache returns immediately without hitting network.
	idx2, err := client.LoadOrRefreshRenoDX(t.Context())
	if err != nil {
		t.Fatalf("fresh LoadOrRefreshRenoDX failed: %v", err)
	}
	if hits.Load() != hitsAfterFirst {
		t.Errorf("expected fresh cache hit with zero network requests, hits went %d -> %d", hitsAfterFirst, hits.Load())
	}
	if m, ok := idx2.MatchRenoDX("1091500", "Cyberpunk 2077", inspect.ArchX64); !ok || m.AddonName != "renodx-cp2077.addon64" {
		t.Errorf("unexpected match from fresh cache: (%+v, %v)", m, ok)
	}

	// 3. Stale cache + offline server gracefully falls back to cached catalog.json.
	idx1.UpdatedAt = time.Now().UTC().Add(-48 * time.Hour)
	if err := client.Save(idx1); err != nil {
		t.Fatalf("Save stale index: %v", err)
	}
	offline = true

	idx3, err := client.LoadOrRefreshRenoDX(t.Context())
	if err != nil {
		t.Fatalf("offline fallback should succeed using stale cached index, got err: %v", err)
	}
	if m, ok := idx3.MatchRenoDX("1091500", "Cyberpunk 2077", inspect.ArchX64); !ok || m.AddonName != "renodx-cp2077.addon64" {
		t.Errorf("unexpected match from stale offline fallback: (%+v, %v)", m, ok)
	}
}

func TestNormalizeRenoDXStatus(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{raw: ":white_check_mark:", want: "Working"},
		{raw: ":white_check_mark: Working", want: "Working"},
		{raw: ":construction:", want: "WIP"},
		{raw: ":warning:", want: "Partial"},
		{raw: ":test_tube:", want: "Beta"},
		{raw: ":x:", want: "Broken"},
		{raw: ":unknown_custom_emoji:", want: ""},
		{raw: "**Beta**", want: "Beta"},
		{raw: "Working", want: "Working"},
		{raw: "", want: ""},
	}
	for _, tc := range tests {
		if got := NormalizeRenoDXStatus(tc.raw); got != tc.want {
			t.Errorf("NormalizeRenoDXStatus(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	md := "| Name | Maintainer | Snapshot | Status |\n" +
		"| --- | --- | --- | --- |\n" +
		"| Final Fantasy VII Remake | Voosh | [Snapshot](https://github.com/clshortfuse/renodx/releases/download/snapshot/renodx-ff7remake.addon64) | :white_check_mark: |\n"
	mods := ParseRenoDXModsMarkdown(md)
	if len(mods) != 1 || mods[0].Status != "Working" {
		t.Fatalf("parsed mods = %+v, want single mod with Status=Working", mods)
	}
}
