package steam

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleLocalConfig = `// Steam user config header comment
"UserLocalConfigStore"
{
	"WebStorage"
	{
		"Note"		"line one with {braces}
line two with // fake comment"
	}
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				// User apps section comment
				"apps"
				{
					"1091500"
					{
						"LastPlayed"		"1735000000"
						// Existing launch options comment
						"LaunchOptions"		"MANGOHUD=1 %command% --launcher-skip"
						"cloud"
						{
							"last_sync_state"		"synchronized"
						}
					}
					"1245620"
					{
						"LastPlayed"		"1734000000"
					}
				}
			}
		}
	}
}
`

func TestReadLaunchOptionsContent(t *testing.T) {
	opts, found, err := ReadLaunchOptionsContent(sampleLocalConfig, "1091500")
	if err != nil {
		t.Fatalf("ReadLaunchOptionsContent(1091500) failed: %v", err)
	}
	if !found || opts != "MANGOHUD=1 %command% --launcher-skip" {
		t.Fatalf("got (%q, %v), want (%q, true)", opts, found, "MANGOHUD=1 %command% --launcher-skip")
	}

	opts2, found2, err := ReadLaunchOptionsContent(sampleLocalConfig, "1245620")
	if err != nil {
		t.Fatalf("ReadLaunchOptionsContent(1245620) failed: %v", err)
	}
	if found2 || opts2 != "" {
		t.Fatalf("got (%q, %v), want (\"\", false)", opts2, found2)
	}
}

func TestPatchLocalConfigSurgicalPreservationAndIdempotency(t *testing.T) {
	// Case 1: Update existing LaunchOptions in place while preserving all comments, formatting, and multi-line strings.
	patched, changed, prev, next, err := PatchLocalConfigContent(sampleLocalConfig, "1091500", "solas")
	if err != nil {
		t.Fatalf("PatchLocalConfigContent(1091500) failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}
	if prev != "MANGOHUD=1 %command% --launcher-skip" {
		t.Errorf("prev = %q", prev)
	}
	wantNext := "solas run -- %command%"
	if next != wantNext {
		t.Errorf("next = %q, want %q", next, wantNext)
	}

	// Verify untouched comments, key order, and multiline value survived verbatim.
	for _, mustKeep := range []string{
		"// Steam user config header comment",
		"line one with {braces}\nline two with // fake comment",
		"// User apps section comment",
		"// Existing launch options comment",
		`"LastPlayed"		"1735000000"`,
		`"last_sync_state"		"synchronized"`,
	} {
		if !strings.Contains(patched, mustKeep) {
			t.Errorf("patched localconfig missing preserved fragment %q", mustKeep)
		}
	}

	// Idempotency: patching again must report changed=false and return byte-identical output.
	patched2, changed2, prev2, next2, err := PatchLocalConfigContent(patched, "1091500", "solas")
	if err != nil {
		t.Fatalf("second PatchLocalConfigContent failed: %v", err)
	}
	if changed2 || patched2 != patched || prev2 != wantNext || next2 != wantNext {
		t.Fatalf("second patch not idempotent: changed=%v prev=%q next=%q", changed2, prev2, next2)
	}

	// Case 2: Insert LaunchOptions into existing app block without LaunchOptions.
	patchedApp2, changedApp2, _, nextApp2, err := PatchLocalConfigContent(sampleLocalConfig, "1245620", "solas")
	if err != nil {
		t.Fatalf("PatchLocalConfigContent(1245620) failed: %v", err)
	}
	if !changedApp2 || nextApp2 != "solas run -- %command%" {
		t.Fatalf("1245620 patch = (changed=%v, next=%q)", changedApp2, nextApp2)
	}
	readBack, found, err := ReadLaunchOptionsContent(patchedApp2, "1245620")
	if err != nil || !found || readBack != "solas run -- %command%" {
		t.Fatalf("read back 1245620 = (%q, %v, %v)", readBack, found, err)
	}
	// Idempotent on second pass.
	patchedApp2Again, changedAgain, _, _, err := PatchLocalConfigContent(patchedApp2, "1245620", "solas")
	if err != nil || changedAgain || patchedApp2Again != patchedApp2 {
		t.Fatalf("1245620 second patch not idempotent: changed=%v err=%v", changedAgain, err)
	}

	// Case 3: Insert brand-new app block under apps when appID is absent.
	patchedNew, changedNew, _, nextNew, err := PatchLocalConfigContent(sampleLocalConfig, "999999", "solas")
	if err != nil {
		t.Fatalf("PatchLocalConfigContent(999999) failed: %v", err)
	}
	if !changedNew || nextNew != "solas run -- %command%" {
		t.Fatalf("999999 patch = (changed=%v, next=%q)", changedNew, nextNew)
	}
	readNew, foundNew, err := ReadLaunchOptionsContent(patchedNew, "999999")
	if err != nil || !foundNew || readNew != "solas run -- %command%" {
		t.Fatalf("read back 999999 = (%q, %v, %v)", readNew, foundNew, err)
	}
	// Existing app 1091500 untouched.
	read1091500, found1091500, err := ReadLaunchOptionsContent(patchedNew, "1091500")
	if err != nil || !found1091500 || read1091500 != "MANGOHUD=1 %command% --launcher-skip" {
		t.Fatalf("1091500 was disturbed: (%q, %v, %v)", read1091500, found1091500, err)
	}
}

func TestPatchLocalConfigPreservesCRLFAndEscapes(t *testing.T) {
	crlf := strings.ReplaceAll(sampleLocalConfig, "\n", "\r\n")
	patched, changed, _, _, err := PatchLocalConfigContent(crlf, "1245620", "/opt/my solas/solas")
	if err != nil {
		t.Fatalf("CRLF patch failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}
	if strings.Contains(strings.ReplaceAll(patched, "\r\n", ""), "\n") {
		t.Fatalf("CRLF file acquired bare LF newlines")
	}
	got, found, err := ReadLaunchOptionsContent(patched, "1245620")
	if err != nil || !found {
		t.Fatalf("read back failed: (%q, %v, %v)", got, found, err)
	}
	want := `"/opt/my solas/solas" run -- %command%`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHookLocalConfigRefusesWhenSteamRunningAndBacksUpFirst(t *testing.T) {
	dir := t.TempDir()
	vdfPath := filepath.Join(dir, "localconfig.vdf")
	if err := os.WriteFile(vdfPath, []byte(sampleLocalConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	// Refuse while Steam is running: file must remain untouched and no backup created.
	_, err := HookLocalConfigWithOptions(vdfPath, "1245620", "solas", HookOptions{
		SteamRunningCheck: func() bool { return true },
	})
	if !errors.Is(err, ErrSteamRunning) {
		t.Fatalf("expected ErrSteamRunning, got %v", err)
	}
	afterRefusal, err := os.ReadFile(vdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRefusal) != sampleLocalConfig {
		t.Fatalf("localconfig.vdf was modified despite Steam running")
	}

	// Succeed when Steam is stopped: backup must contain exact original bytes.
	fixedTime := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	res, err := HookLocalConfigWithOptions(vdfPath, "1245620", "solas", HookOptions{
		SteamRunningCheck: func() bool { return false },
		Now:               func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("HookLocalConfigWithOptions failed: %v", err)
	}
	if !res.Changed || res.BackupPath == "" {
		t.Fatalf("unexpected HookResult: %+v", res)
	}

	backupBytes, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatalf("read backup failed: %v", err)
	}
	if string(backupBytes) != sampleLocalConfig {
		t.Fatalf("backup content does not match original localconfig.vdf")
	}

	// Second call is idempotent and does not create another backup or modify file.
	res2, err := HookLocalConfigWithOptions(vdfPath, "1245620", "solas", HookOptions{
		SteamRunningCheck: func() bool { return false },
		Now:               func() time.Time { return fixedTime.Add(time.Second) },
	})
	if err != nil {
		t.Fatalf("second HookLocalConfigWithOptions failed: %v", err)
	}
	if res2.Changed || res2.BackupPath != "" {
		t.Fatalf("expected no-op on second hook, got %+v", res2)
	}
}

func TestHookLaunchOptionsCases(t *testing.T) {
	tests := []struct {
		existing string
		want     string
	}{
		{"", "solas run -- %command%"},
		{"--skip-launcher -novid", "solas run -- %command%"},
		{"PROTON_LOG=1 %command% -dx12", "solas run -- %command%"},
		{"DXVK_HDR=1 mangohud /usr/local/bin/solas run -- %command%", "solas run -- %command%"},
		{"solas run -- %command%", "solas run -- %command%"},
		{"/usr/local/bin/solas run -- %command%", "/usr/local/bin/solas run -- %command%"},
		{`"/opt/my solas/solas" run -- %command%`, `"/opt/my solas/solas" run -- %command%`},
	}

	for _, tc := range tests {
		if got := HookLaunchOptions(tc.existing, "solas"); got != tc.want {
			t.Errorf("HookLaunchOptions(%q) = %q, want %q", tc.existing, got, tc.want)
		}
	}

	// Explicit binary path updates a moved Solas binary hook cleanly.
	moved := HookLaunchOptions("/old/bin/solas run -- %command%", "/new/bin/solas")
	if moved != "/new/bin/solas run -- %command%" {
		t.Errorf("HookLaunchOptions(moved) = %q, want %q", moved, "/new/bin/solas run -- %command%")
	}
}

func TestPatchLocalConfigSingleLineBlockConditionalsAndMalformedEOF(t *testing.T) {
	// Single-line non-empty app block must preserve existing keys.
	singleLine := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"1245620" { "LastPlayed" "1734000000" }
				}
			}
		}
	}
}
`
	patched, changed, _, _, err := PatchLocalConfigContent(singleLine, "1245620", "solas")
	if err != nil {
		t.Fatalf("PatchLocalConfigContent(single-line) failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected changed=true")
	}
	if !strings.Contains(patched, `"LastPlayed" "1734000000"`) {
		t.Fatalf("single-line patch dropped LastPlayed:\n%s", patched)
	}
	got, found, err := ReadLaunchOptionsContent(patched, "1245620")
	if err != nil || !found || got != "solas run -- %command%" {
		t.Fatalf("read back single-line = (%q, %v, %v)", got, found, err)
	}

	// Valve conditional tags like [$WIN32] must not desynchronize key/value pairs.
	withCond := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps" [$LINUX]
				{
					"1091500"
					{
						"LastPlayed"		"1735000000" [$WIN32]
						"LaunchOptions"		"MANGOHUD=1 %command%"
					}
				}
			}
		}
	}
}
`
	condOpts, condFound, err := ReadLaunchOptionsContent(withCond, "1091500")
	if err != nil || !condFound || condOpts != "MANGOHUD=1 %command%" {
		t.Fatalf("conditional read = (%q, %v, %v)", condOpts, condFound, err)
	}

	// Truncated VDF with unclosed braces must return an error.
	truncated := `"UserLocalConfigStore" { "Software" { "Valve" { "Steam" { "apps" { "1091500" { "LaunchOptions" "foo" }`
	if _, _, _, _, err := PatchLocalConfigContent(truncated, "1091500", "solas"); err == nil {
		t.Fatalf("expected error for truncated localconfig.vdf")
	}
	if _, err := readAllLaunchOptionsContent(truncated); err == nil {
		t.Fatalf("expected error from readAllLaunchOptionsContent for truncated VDF")
	}
}

func TestHookLocalConfigBackupPermissionsCollisionAndSymlink(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real_localconfig.vdf")
	linkPath := filepath.Join(dir, "localconfig.vdf")
	if err := os.WriteFile(realPath, []byte(sampleLocalConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}

	fixedTime := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	res1, err := HookLocalConfigWithOptions(linkPath, "1245620", "solas", HookOptions{
		SteamRunningCheck: func() bool { return false },
		Now:               func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("first HookLocalConfigWithOptions failed: %v", err)
	}
	fi, err := os.Stat(res1.BackupPath)
	if err != nil {
		t.Fatalf("stat backup1: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("backup permissions = %04o, want 0600", fi.Mode().Perm())
	}

	// Symlink must still be a symlink pointing to realPath.
	lfi, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("lstat symlink: %v", err)
	}
	if lfi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("expected %s to remain a symlink after hook", linkPath)
	}

	// Second hook on another app at the EXACT same timestamp must not overwrite backup1.
	res2, err := HookLocalConfigWithOptions(linkPath, "1091500", "solas", HookOptions{
		SteamRunningCheck: func() bool { return false },
		Now:               func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("second HookLocalConfigWithOptions failed: %v", err)
	}
	if res2.BackupPath == res1.BackupPath {
		t.Fatalf("same-second backup collided and overwrote %s", res1.BackupPath)
	}
	origBackup, err := os.ReadFile(res1.BackupPath)
	if err != nil || string(origBackup) != sampleLocalConfig {
		t.Fatalf("first backup was corrupted or overwritten")
	}
}

func TestHookLaunchOptionsUpdatesMovedBinaryAndMultiAccountPrecedence(t *testing.T) {
	// Moved solas binary path should be updated cleanly to the new binary path.
	updated := HookLaunchOptions("/old/bin/solas run -- %command%", "/new/bin/solas")
	if updated != "/new/bin/solas run -- %command%" {
		t.Fatalf("HookLaunchOptions moved binary = %q", updated)
	}

	// Multi-account userdata: skip userdata/0 and userdata/anonymous, prefer newest valid account.
	steamRoot := t.TempDir()
	for _, acct := range []string{"0", "anonymous", "111111", "222222"} {
		dir := filepath.Join(steamRoot, "userdata", acct, "config")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "localconfig.vdf")
		if err := os.WriteFile(p, []byte(sampleLocalConfig), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	older := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(filepath.Join(steamRoot, "userdata", "111111", "config", "localconfig.vdf"), older, older)
	_ = os.Chtimes(filepath.Join(steamRoot, "userdata", "222222", "config", "localconfig.vdf"), newer, newer)

	paths, err := FindLocalConfigPaths(steamRoot)
	if err != nil {
		t.Fatalf("FindLocalConfigPaths failed: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("FindLocalConfigPaths returned %d paths (%v), want 2 (excluding 0 and anonymous)", len(paths), paths)
	}
	if !strings.Contains(paths[0], filepath.Join("userdata", "222222")) {
		t.Errorf("expected newest account 222222 first, got %v", paths)
	}
}

func TestUnpatchLocalConfigSurgicalRestoreClearAndIdempotency(t *testing.T) {
	// Hook app 1091500 (which had MANGOHUD=1 %command% --launcher-skip), then unhook restoring previous options.
	hooked, changed, prev, next, err := PatchLocalConfigContent(sampleLocalConfig, "1091500", "solas")
	if err != nil || !changed || next != "solas run -- %command%" {
		t.Fatalf("setup hook failed: changed=%v prev=%q next=%q err=%v", changed, prev, next, err)
	}

	restored, unChanged, unPrev, unNext, err := UnpatchLocalConfigContent(hooked, "1091500", prev)
	if err != nil {
		t.Fatalf("UnpatchLocalConfigContent(restore) failed: %v", err)
	}
	if !unChanged || unPrev != "solas run -- %command%" || unNext != prev {
		t.Fatalf("unexpected restore result: changed=%v prev=%q next=%q", unChanged, unPrev, unNext)
	}
	// Restoring the exact previous options should reproduce sampleLocalConfig byte-for-byte!
	if restored != sampleLocalConfig {
		t.Fatalf("restored localconfig differs from original:\ngot:\n%s\nwant:\n%s", restored, sampleLocalConfig)
	}

	// Unhooking a non-hooked app must be a no-op and never clobber custom options.
	noop, noopChanged, noopPrev, noopNext, err := UnpatchLocalConfigContent(sampleLocalConfig, "1091500", "")
	if err != nil || noopChanged || noop != sampleLocalConfig || noopPrev != prev || noopNext != prev {
		t.Fatalf("expected no-op on non-hooked app, got changed=%v prev=%q next=%q err=%v", noopChanged, noopPrev, noopNext, err)
	}

	// Unhooking with empty restoreOptions clears LaunchOptions to "" and is idempotent.
	cleared, clrChanged, _, clrNext, err := UnpatchLocalConfigContent(hooked, "1091500", "")
	if err != nil || !clrChanged || clrNext != "" {
		t.Fatalf("clear unhook failed: changed=%v next=%q err=%v", clrChanged, clrNext, err)
	}
	readCleared, foundCleared, err := ReadLaunchOptionsContent(cleared, "1091500")
	if err != nil || !foundCleared || readCleared != "" {
		t.Fatalf("read back cleared = (%q, %v, %v)", readCleared, foundCleared, err)
	}
	clearedAgain, clrAgainChanged, _, _, err := UnpatchLocalConfigContent(cleared, "1091500", "")
	if err != nil || clrAgainChanged || clearedAgain != cleared {
		t.Fatalf("second unhook not idempotent: changed=%v err=%v", clrAgainChanged, err)
	}

	// Restoring a value that is itself a Solas hook must clear to "" instead of re-hooking.
	noRehook, nrChanged, _, nrNext, err := UnpatchLocalConfigContent(hooked, "1091500", "solas run -- %command%")
	if err != nil || !nrChanged || nrNext != "" || IsHooked(nrNext) {
		t.Fatalf("restoreOptions containing hook should clear, got changed=%v next=%q err=%v", nrChanged, nrNext, err)
	}
	if !strings.Contains(noRehook, "// Existing launch options comment") {
		t.Errorf("unhook lost surrounding comment")
	}

	// Unhooking an app without LaunchOptions is a no-op.
	absent, absChanged, _, _, err := UnpatchLocalConfigContent(sampleLocalConfig, "1245620", "foo")
	if err != nil || absChanged || absent != sampleLocalConfig {
		t.Fatalf("expected no-op for app without LaunchOptions, got changed=%v err=%v", absChanged, err)
	}
}

func TestUnhookLocalConfigRefusesWhenSteamRunningAndBacksUp(t *testing.T) {
	dir := t.TempDir()
	vdfPath := filepath.Join(dir, "localconfig.vdf")
	hooked, _, prev, _, err := PatchLocalConfigContent(sampleLocalConfig, "1091500", "solas")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vdfPath, []byte(hooked), 0o644); err != nil {
		t.Fatal(err)
	}

	// Refuse while Steam is running.
	_, err = UnhookLocalConfigWithOptions(vdfPath, "1091500", prev, HookOptions{
		SteamRunningCheck: func() bool { return true },
	})
	if !errors.Is(err, ErrSteamRunning) {
		t.Fatalf("expected ErrSteamRunning, got %v", err)
	}

	// Succeed when Steam is stopped: backup created and original options restored.
	fixedTime := time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC)
	res, err := UnhookLocalConfigWithOptions(vdfPath, "1091500", prev, HookOptions{
		SteamRunningCheck: func() bool { return false },
		Now:               func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("UnhookLocalConfigWithOptions failed: %v", err)
	}
	if !res.Changed || res.BackupPath == "" || res.NewOptions != prev {
		t.Fatalf("unexpected UnhookResult: %+v", res)
	}
	backupBytes, err := os.ReadFile(res.BackupPath)
	if err != nil || string(backupBytes) != hooked {
		t.Fatalf("backup did not match pre-unhook content")
	}
	afterBytes, err := os.ReadFile(vdfPath)
	if err != nil || string(afterBytes) != sampleLocalConfig {
		t.Fatalf("unhooked file did not match original sampleLocalConfig")
	}
}
