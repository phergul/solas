package steam

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLibraryFoldersModernAndLegacy(t *testing.T) {
	modernVDF := `"libraryfolders"
{
	"0"
	{
		"path"		"/home/user/.local/share/Steam"
		"label"		""
		"apps"
		{
			"1245620"		"51200000000"
		}
	}
	"1"
	{
		"path"		"/mnt/games/SteamLibrary"
		"label"		"Games SSD"
	}
}`

	paths, err := ParseLibraryFoldersReader(strings.NewReader(modernVDF))
	if err != nil {
		t.Fatalf("ParseLibraryFoldersReader(modern) failed: %v", err)
	}
	want := []string{"/home/user/.local/share/Steam", "/mnt/games/SteamLibrary"}
	if len(paths) != len(want) || paths[0] != want[0] || paths[1] != want[1] {
		t.Fatalf("modern paths = %v, want %v", paths, want)
	}

	legacyVDF := `"LibraryFolders"
{
	"TimeNextStatsReport"		"1600000000"
	"ContentStatsID"		"-123456"
	"1"		"/mnt/hdd/SteamLibrary"
	"2"		"/mnt/nvme/SteamLibrary"
}`

	legacyPaths, err := ParseLibraryFoldersReader(strings.NewReader(legacyVDF))
	if err != nil {
		t.Fatalf("ParseLibraryFoldersReader(legacy) failed: %v", err)
	}
	wantLegacy := []string{"/mnt/hdd/SteamLibrary", "/mnt/nvme/SteamLibrary"}
	if len(legacyPaths) != len(wantLegacy) || legacyPaths[0] != wantLegacy[0] || legacyPaths[1] != wantLegacy[1] {
		t.Fatalf("legacy paths = %v, want %v", legacyPaths, wantLegacy)
	}
}

func TestParseAppManifest(t *testing.T) {
	acf := `"AppState"
{
	"appid"		"1091500"
	"Universe"		"1"
	"name"		"Cyberpunk 2077"
	"StateFlags"		"4"
	"installdir"		"Cyberpunk 2077"
	"LastUpdated"		"1735000000"
	"SizeOnDisk"		"85000000000"
}`

	m, err := ParseAppManifestReader(strings.NewReader(acf))
	if err != nil {
		t.Fatalf("ParseAppManifestReader failed: %v", err)
	}
	if m.AppID != "1091500" {
		t.Errorf("AppID = %q, want %q", m.AppID, "1091500")
	}
	if m.Name != "Cyberpunk 2077" {
		t.Errorf("Name = %q, want %q", m.Name, "Cyberpunk 2077")
	}
	if m.InstallDir != "Cyberpunk 2077" {
		t.Errorf("InstallDir = %q, want %q", m.InstallDir, "Cyberpunk 2077")
	}
	if m.SizeOnDisk != 85000000000 {
		t.Errorf("SizeOnDisk = %d, want %d", m.SizeOnDisk, int64(85000000000))
	}
	if m.StateFlags != 4 {
		t.Errorf("StateFlags = %d, want 4", m.StateFlags)
	}

	// Missing appid must fail.
	if _, err := ParseAppManifestReader(strings.NewReader(`"AppState" { "name" "Broken" }`)); err == nil {
		t.Fatalf("expected error for manifest missing appid")
	}
}

func TestFindArtworkLayouts(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "appcache", "librarycache")

	// App 100: modern hashed subdirectory + direct hero
	writeTestFile(t, filepath.Join(cache, "100", "library_hero.jpg"), "hero")
	writeTestFile(t, filepath.Join(cache, "100", "abcdef1234", "library_600x900.jpg"), "capsule")
	writeTestFile(t, filepath.Join(cache, "100", "abcdef1234", "logo.png"), "logo")

	art100 := FindArtwork(root, "100")
	if filepath.Base(art100.Hero) != "library_hero.jpg" {
		t.Errorf("Hero = %q, want library_hero.jpg", art100.Hero)
	}
	if !strings.Contains(art100.Capsule, "abcdef1234") || filepath.Base(art100.Capsule) != "library_600x900.jpg" {
		t.Errorf("Capsule = %q, want hashed subdir library_600x900.jpg", art100.Capsule)
	}
	if filepath.Base(art100.Logo) != "logo.png" {
		t.Errorf("Logo = %q, want logo.png", art100.Logo)
	}

	// App 200: legacy flat fallback naming
	writeTestFile(t, filepath.Join(cache, "200_header.jpg"), "legacy-capsule")
	writeTestFile(t, filepath.Join(cache, "200_library_hero.png"), "legacy-hero")

	art200 := FindArtwork(root, "200")
	if filepath.Base(art200.Capsule) != "200_header.jpg" {
		t.Errorf("legacy Capsule = %q, want 200_header.jpg", art200.Capsule)
	}
	if filepath.Base(art200.Hero) != "200_library_hero.png" {
		t.Errorf("legacy Hero = %q, want 200_library_hero.png", art200.Hero)
	}
	if art200.Logo != "" {
		t.Errorf("legacy Logo = %q, want empty", art200.Logo)
	}
}

func TestDiscoverRootsAndScanLibraries(t *testing.T) {
	home := t.TempDir()
	nativeRoot := filepath.Join(home, ".local", "share", "Steam")
	flatpakRoot := filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam")
	snapRoot := filepath.Join(home, "snap", "steam", "common", ".local", "share", "Steam")
	extraLib := filepath.Join(t.TempDir(), "GamesDrive")

	mustMkdirAll(t, filepath.Join(nativeRoot, "steamapps", "common", "Alpha Game"))
	mustMkdirAll(t, filepath.Join(nativeRoot, "steamapps", "common", "Proton 9.0"))
	mustMkdirAll(t, filepath.Join(nativeRoot, "steamapps", "common", "Steamworks Shared"))
	mustMkdirAll(t, filepath.Join(nativeRoot, "steamapps", "compatdata", "1001", "pfx"))
	writeTestFile(t, filepath.Join(nativeRoot, "steamapps", "compatdata", "1001", "version"), "9.0-4\n")

	mustMkdirAll(t, filepath.Join(extraLib, "steamapps", "common", "Beta Game"))
	mustMkdirAll(t, filepath.Join(extraLib, "steamapps", "compatdata", "2002", "pfx"))
	writeTestFile(t, filepath.Join(extraLib, "steamapps", "compatdata", "2002", "version"), "GE-Proton9-22\n")

	mustMkdirAll(t, filepath.Join(flatpakRoot, "steamapps", "common", "Gamma Game"))
	mustMkdirAll(t, filepath.Join(snapRoot, "steamapps", "common", "Delta Game"))

	// Create ~/.steam/steam and snap .steam/steam symlinks to verify deduplication.
	mustMkdirAll(t, filepath.Join(home, ".steam"))
	if err := os.Symlink(nativeRoot, filepath.Join(home, ".steam", "steam")); err != nil {
		t.Fatalf("symlink failed: %v", err)
	}
	mustMkdirAll(t, filepath.Join(home, "snap", "steam", "common", ".steam"))
	if err := os.Symlink(snapRoot, filepath.Join(home, "snap", "steam", "common", ".steam", "steam")); err != nil {
		t.Fatalf("snap symlink failed: %v", err)
	}

	// Write libraryfolders.vdf pointing to both nativeRoot and extraLib.
	vdfContent := `"libraryfolders"
{
	"0"
	{
		"path"		"` + nativeRoot + `"
	}
	"1"
	{
		"path"		"` + extraLib + `"
	}
}`
	writeTestFile(t, filepath.Join(nativeRoot, "steamapps", "libraryfolders.vdf"), vdfContent)

	// App manifests in nativeRoot (1 real game + 2 tools that must be filtered out).
	writeTestFile(t, filepath.Join(nativeRoot, "steamapps", "appmanifest_1001.acf"), `"AppState"
{
	"appid" "1001"
	"name" "Alpha Game"
	"installdir" "Alpha Game"
	"SizeOnDisk" "1024"
}`)
	writeTestFile(t, filepath.Join(nativeRoot, "steamapps", "appmanifest_2805730.acf"), `"AppState"
{
	"appid" "2805730"
	"name" "Proton 9.0"
	"installdir" "Proton 9.0"
}`)
	writeTestFile(t, filepath.Join(nativeRoot, "steamapps", "appmanifest_228980.acf"), `"AppState"
{
	"appid" "228980"
	"name" "Steamworks Common Redistributables"
	"installdir" "Steamworks Shared"
}`)

	// App manifest in extraLib.
	writeTestFile(t, filepath.Join(extraLib, "steamapps", "appmanifest_2002.acf"), `"AppState"
{
	"appid" "2002"
	"name" "Beta Game"
	"installdir" "Beta Game"
	"SizeOnDisk" "2048"
}`)

	// App manifest in Flatpak root.
	writeTestFile(t, filepath.Join(flatpakRoot, "steamapps", "appmanifest_3003.acf"), `"AppState"
{
	"appid" "3003"
	"name" "Gamma Game"
	"installdir" "Gamma Game"
	"SizeOnDisk" "4096"
}`)

	// App manifest in Snap root.
	writeTestFile(t, filepath.Join(snapRoot, "steamapps", "appmanifest_4004.acf"), `"AppState"
{
	"appid" "4004"
	"name" "Delta Game"
	"installdir" "Delta Game"
	"SizeOnDisk" "8192"
}`)

	roots := DiscoverRootsFromHome(home, "")
	if len(roots) != 3 {
		t.Fatalf("DiscoverRootsFromHome returned %d roots (%+v), want 3 (native deduped + flatpak + snap deduped)", len(roots), roots)
	}
	if roots[0].Type != InstallNative || roots[1].Type != InstallFlatpak || roots[2].Type != InstallSnap {
		t.Errorf("root types = [%s, %s, %s], want [Native, Flatpak, Snap]", roots[0].Type, roots[1].Type, roots[2].Type)
	}

	games, err := ScanRoots(roots)
	if err != nil {
		t.Fatalf("ScanRoots failed: %v", err)
	}
	if len(games) != 4 {
		t.Fatalf("ScanRoots returned %d games (%+v), want 4", len(games), games)
	}

	if games[0].AppID != "1001" || games[0].ProtonVersion != "9.0-4" || games[0].PrefixPath == "" {
		t.Errorf("unexpected game[0]: %+v", games[0])
	}
	if games[1].AppID != "2002" || games[1].ProtonVersion != "GE-Proton9-22" || games[1].PrefixPath == "" {
		t.Errorf("unexpected game[1]: %+v", games[1])
	}
	if games[2].AppID != "4004" || games[2].Name != "Delta Game" {
		t.Errorf("unexpected game[2]: %+v", games[2])
	}
	if games[3].AppID != "3003" || games[3].PrefixPath != "" {
		t.Errorf("unexpected game[3]: %+v", games[3])
	}
}

func TestScanRootsRejectsTraversalInstallDir(t *testing.T) {
	root := t.TempDir()
	commonDir := filepath.Join(root, "steamapps", "common")
	outsideDir := filepath.Join(root, "escaped-dir")
	mustMkdirAll(t, commonDir)
	mustMkdirAll(t, outsideDir)

	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_9001.acf"), `"AppState"
{
	"appid" "9001"
	"name" "Traversal Game"
	"installdir" "../../escaped-dir"
}`)
	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_9002.acf"), `"AppState"
{
	"appid" "9002"
	"name" "Absolute Game"
	"installdir" "`+outsideDir+`"
}`)

	games, err := ScanRoots([]Root{{Path: root, Type: InstallNative}})
	if err != nil {
		t.Fatalf("ScanRoots failed: %v", err)
	}
	if len(games) != 0 {
		t.Fatalf("expected traversal installdirs to be skipped, got %+v", games)
	}
}

func TestStateFlagsAndProtonToolFilter(t *testing.T) {
	if isSteamTool("999999", "Proton Pulse", "Proton Pulse") {
		t.Errorf("real game 'Proton Pulse' must not be filtered as a Steam Proton tool")
	}
	for _, tool := range []string{"Proton Experimental", "Proton 9.0", "Proton Hotfix", "Proton - Experimental", "GE-Proton9-20"} {
		if !isSteamTool("999999", tool, tool) {
			t.Errorf("expected %q to be detected as a Steam tool", tool)
		}
	}

	root := t.TempDir()
	mustMkdirAll(t, filepath.Join(root, "steamapps", "common", "InstalledGame"))
	mustMkdirAll(t, filepath.Join(root, "steamapps", "common", "UninstalledGame"))
	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_100.acf"), `"AppState" { "appid" "100" "name" "InstalledGame" "installdir" "InstalledGame" "StateFlags" "4" }`)
	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_200.acf"), `"AppState" { "appid" "200" "name" "UninstalledGame" "installdir" "UninstalledGame" "StateFlags" "2" }`)

	games, err := ScanRoots([]Root{{Path: root, Type: InstallNative}})
	if err != nil {
		t.Fatalf("ScanRoots failed: %v", err)
	}
	if len(games) != 1 || games[0].AppID != "100" {
		t.Fatalf("expected only installed game 100, got %+v", games)
	}

	// Exclude userdata/0 and userdata/anonymous from FindLocalConfigPaths.
	writeTestFile(t, filepath.Join(root, "userdata", "0", "config", "localconfig.vdf"), `"UserLocalConfigStore" {}`)
	writeTestFile(t, filepath.Join(root, "userdata", "anonymous", "config", "localconfig.vdf"), `"UserLocalConfigStore" {}`)
	writeTestFile(t, filepath.Join(root, "userdata", "123456", "config", "localconfig.vdf"), `"UserLocalConfigStore" {}`)
	paths, err := FindLocalConfigPaths(root)
	if err != nil {
		t.Fatalf("FindLocalConfigPaths failed: %v", err)
	}
	if len(paths) != 1 || !strings.Contains(paths[0], filepath.Join("userdata", "123456")) {
		t.Fatalf("expected only account 123456 localconfig.vdf, got %v", paths)
	}
}

func TestScanAndFindLocalConfigWithGlobMetacharactersInPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "Steam [2]")
	extraLib := filepath.Join(base, "Games [2]")

	mustMkdirAll(t, filepath.Join(root, "steamapps", "common", "Bracket Game"))
	mustMkdirAll(t, filepath.Join(extraLib, "steamapps", "common", "Drive Game"))

	vdfContent := `"libraryfolders"
{
	"0"
	{
		"path"		"` + root + `"
	}
	"1"
	{
		"path"		"` + extraLib + `"
	}
}`
	writeTestFile(t, filepath.Join(root, "steamapps", "libraryfolders.vdf"), vdfContent)
	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_1001.acf"), `"AppState"
{
	"appid" "1001"
	"name" "Bracket Game"
	"installdir" "Bracket Game"
	"StateFlags" "4"
}`)
	writeTestFile(t, filepath.Join(extraLib, "steamapps", "appmanifest_2002.acf"), `"AppState"
{
	"appid" "2002"
	"name" "Drive Game"
	"installdir" "Drive Game"
	"StateFlags" "4"
}`)
	localCfg := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"1001"
					{
						"LaunchOptions"		"solas run -- %command%"
					}
				}
			}
		}
	}
}`
	writeTestFile(t, filepath.Join(root, "userdata", "987654", "config", "localconfig.vdf"), localCfg)

	paths, err := FindLocalConfigPaths(root)
	if err != nil {
		t.Fatalf("FindLocalConfigPaths(%q) failed: %v", root, err)
	}
	if len(paths) != 1 || !strings.Contains(paths[0], "Steam [2]") {
		t.Fatalf("FindLocalConfigPaths(%q) = %v, want 1 match under Steam [2]", root, paths)
	}

	games, err := ScanRoot(root)
	if err != nil {
		t.Fatalf("ScanRoot(%q) failed: %v", root, err)
	}
	if len(games) != 2 {
		t.Fatalf("ScanRoot(%q) found %d games (%+v), want 2", root, len(games), games)
	}
	if games[0].AppID != "1001" || games[0].LaunchOptions != "solas run -- %command%" {
		t.Errorf("unexpected game[0]: %+v", games[0])
	}
	if games[1].AppID != "2002" || games[1].Name != "Drive Game" {
		t.Errorf("unexpected game[1]: %+v", games[1])
	}
}

func TestScanRootsPreIndexedArtworkAndDuplicatePrecedence(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Steam")
	lib2 := filepath.Join(t.TempDir(), "Library2")

	mustMkdirAll(t, filepath.Join(root, "steamapps", "common", "Alpha Primary"))
	mustMkdirAll(t, filepath.Join(lib2, "steamapps", "common", "Alpha Secondary"))
	mustMkdirAll(t, filepath.Join(lib2, "steamapps", "common", "Legacy Art Game"))

	vdf := `"libraryfolders"
{
	"0" { "path" "` + root + `" }
	"1" { "path" "` + lib2 + `" }
}`
	writeTestFile(t, filepath.Join(root, "steamapps", "libraryfolders.vdf"), vdf)

	// Duplicate AppID 500 in both root and lib2: root (library 0) must win deterministically.
	writeTestFile(t, filepath.Join(root, "steamapps", "appmanifest_500.acf"), `"AppState"
{
	"appid" "500"
	"name" "Alpha Primary"
	"StateFlags" "4"
	"installdir" "Alpha Primary"
}`)
	writeTestFile(t, filepath.Join(lib2, "steamapps", "appmanifest_500.acf"), `"AppState"
{
	"appid" "500"
	"name" "Alpha Secondary"
	"StateFlags" "4"
	"installdir" "Alpha Secondary"
}`)
	writeTestFile(t, filepath.Join(lib2, "steamapps", "appmanifest_600.acf"), `"AppState"
{
	"appid" "600"
	"name" "Legacy Art Game"
	"StateFlags" "4"
	"installdir" "Legacy Art Game"
}`)

	cacheDir := filepath.Join(root, "appcache", "librarycache")
	writeTestFile(t, filepath.Join(cacheDir, "500", "hashdir", "library_600x900.jpg"), "cap500")
	writeTestFile(t, filepath.Join(cacheDir, "500", "library_hero.jpg"), "hero500")
	writeTestFile(t, filepath.Join(cacheDir, "600_header.jpg"), "legacy-cap600")
	writeTestFile(t, filepath.Join(cacheDir, "600_logo.png"), "legacy-logo600")

	games, err := ScanRoot(root)
	if err != nil {
		t.Fatalf("ScanRoot failed: %v", err)
	}
	if len(games) != 2 {
		t.Fatalf("got %d games (%+v), want 2", len(games), games)
	}
	if games[0].AppID != "500" || games[0].Name != "Alpha Primary" {
		t.Errorf("games[0] = %+v, want AppID 500 Alpha Primary (first library precedence)", games[0])
	}
	if filepath.Base(games[0].Artwork.Capsule) != "library_600x900.jpg" || filepath.Base(games[0].Artwork.Hero) != "library_hero.jpg" {
		t.Errorf("games[0].Artwork = %+v, want capsule+hero", games[0].Artwork)
	}
	if games[1].AppID != "600" || filepath.Base(games[1].Artwork.Capsule) != "600_header.jpg" || filepath.Base(games[1].Artwork.Logo) != "600_logo.png" {
		t.Errorf("games[1] = %+v, want legacy artwork", games[1])
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	mustMkdirAll(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
