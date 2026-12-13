package steam

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrSteamRunning is returned when refusing to patch localconfig.vdf while Steam is active.
var ErrSteamRunning = errors.New("Steam is currently running; close Steam before modifying localconfig.vdf")

// HookResult reports the outcome of a surgical localconfig.vdf hook operation.
type HookResult struct {
	VDFPath         string
	BackupPath      string
	Changed         bool
	PreviousOptions string
	NewOptions      string
}

// HookOptions configures safety checks for HookLocalConfigWithOptions.
type HookOptions struct {
	SteamRunningCheck func() bool
	Now               func() time.Time
}

// FindLocalConfigPaths locates userdata/<steam3id>/config/localconfig.vdf files under steamRoot,
// sorted with the most recently modified file first.
func FindLocalConfigPaths(steamRoot string) ([]string, error) {
	if strings.TrimSpace(steamRoot) == "" {
		return nil, nil
	}
	pattern := filepath.Join(steamRoot, "userdata", "*", "config", "localconfig.vdf")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, nil
	}

	type timedPath struct {
		path    string
		modTime time.Time
	}
	items := make([]timedPath, 0, len(matches))
	for _, p := range matches {
		var mt time.Time
		if fi, statErr := os.Stat(p); statErr == nil {
			mt = fi.ModTime()
		}
		items = append(items, timedPath{path: p, modTime: mt})
	}

	slices.SortFunc(items, func(a, b timedPath) int {
		if c := b.modTime.Compare(a.modTime); c != 0 {
			return c
		}
		return cmp.Compare(a.path, b.path)
	})

	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.path
	}
	return out, nil
}

type launchOptEntry struct {
	options string
	vdfPath string
}

// readAllLaunchOptions loads LaunchOptions for all apps under steamRoot in one pass per localconfig.vdf,
// preserving first-file-wins precedence (most recently modified first) and returning the primary VDF path.
func readAllLaunchOptions(steamRoot string) (map[string]launchOptEntry, string) {
	paths, err := FindLocalConfigPaths(steamRoot)
	if err != nil || len(paths) == 0 {
		return nil, ""
	}

	firstPath := paths[0]
	var out map[string]launchOptEntry
	for _, p := range paths {
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			continue
		}
		parsed, parseErr := readAllLaunchOptionsContent(string(raw))
		if parseErr != nil || len(parsed) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]launchOptEntry, len(parsed))
		}
		for appID, opts := range parsed {
			if _, exists := out[appID]; !exists {
				out[appID] = launchOptEntry{options: opts, vdfPath: p}
			}
		}
	}
	return out, firstPath
}

// ReadLaunchOptions finds the active localconfig.vdf under steamRoot and reads LaunchOptions for appID.
// Returns (launchOptions, vdfPath, err). If no localconfig.vdf exists, returns ("", "", nil).
func ReadLaunchOptions(steamRoot, appID string) (string, string, error) {
	paths, err := FindLocalConfigPaths(steamRoot)
	if err != nil || len(paths) == 0 {
		return "", "", err
	}

	firstPath := paths[0]
	for _, p := range paths {
		opts, found, readErr := ReadLaunchOptionsFromFile(p, appID)
		if readErr != nil {
			continue
		}
		if found {
			return opts, p, nil
		}
	}
	return "", firstPath, nil
}

// ReadLaunchOptionsFromFile reads LaunchOptions for appID directly from a localconfig.vdf file.
func ReadLaunchOptionsFromFile(vdfPath, appID string) (string, bool, error) {
	raw, err := os.ReadFile(vdfPath)
	if err != nil {
		return "", false, err
	}
	return ReadLaunchOptionsContent(string(raw), appID)
}

// ReadLaunchOptionsContent reads LaunchOptions for appID from localconfig.vdf content.
func ReadLaunchOptionsContent(content, appID string) (string, bool, error) {
	loc, err := locateAppLaunchOptions(content, appID)
	if err != nil {
		return "", false, err
	}
	if !loc.foundLaunchOpt {
		return "", false, nil
	}
	return loc.launchOptValue, true, nil
}

// FormatHookPrefix builds the `solas run --` prefix using solasBin (defaulting to "solas").
func FormatHookPrefix(solasBin string) string {
	bin := strings.TrimSpace(solasBin)
	if bin == "" {
		bin = "solas"
	}
	return quoteShellWord(bin) + " run --"
}

// HookCommand returns the standalone Steam Launch Options hook command (`solas run -- %command%`).
func HookCommand(solasBin string) string {
	return FormatHookPrefix(solasBin) + " %command%"
}

// IsHooked reports whether a Steam LaunchOptions string is cleanly set to `<solas> run -- %command%`.
func IsHooked(launchOptions string) bool {
	words := splitShellWords(launchOptions)
	return len(words) == 4 &&
		strings.EqualFold(filepath.Base(words[0]), "solas") &&
		words[1] == "run" &&
		words[2] == "--" &&
		words[3] == "%command%"
}

// HookLaunchOptions replaces existing Steam LaunchOptions with a clean `<solas> run -- %command%` hook,
// leaving an already-clean Solas hook unchanged.
func HookLaunchOptions(existing, solasBin string) string {
	if IsHooked(existing) {
		return existing
	}
	return HookCommand(solasBin)
}

// HookLocalConfig backs up vdfPath and surgically hooks appID's LaunchOptions.
// Refuses to write while Steam is running.
func HookLocalConfig(vdfPath, appID, solasBin string) (HookResult, error) {
	return HookLocalConfigWithOptions(vdfPath, appID, solasBin, HookOptions{
		SteamRunningCheck: IsSteamRunning,
		Now:               time.Now,
	})
}

// HookLocalConfigWithOptions performs HookLocalConfig with injectable safety/clock hooks.
func HookLocalConfigWithOptions(vdfPath, appID, solasBin string, opts HookOptions) (HookResult, error) {
	checkRunning := opts.SteamRunningCheck
	if checkRunning == nil {
		checkRunning = IsSteamRunning
	}
	if checkRunning() {
		return HookResult{}, ErrSteamRunning
	}

	raw, err := os.ReadFile(vdfPath)
	if err != nil {
		return HookResult{}, fmt.Errorf("read localconfig.vdf: %w", err)
	}

	patched, changed, prevOpts, newOpts, err := PatchLocalConfigContent(string(raw), appID, solasBin)
	if err != nil {
		return HookResult{}, err
	}

	res := HookResult{
		VDFPath:         vdfPath,
		Changed:         changed,
		PreviousOptions: prevOpts,
		NewOptions:      newOpts,
	}
	if !changed {
		return res, nil
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	backupPath, err := writeLocalConfigBackup(vdfPath, raw, nowFn())
	if err != nil {
		return HookResult{}, err
	}
	res.BackupPath = backupPath

	perm := os.FileMode(0o644)
	if fi, statErr := os.Stat(vdfPath); statErr == nil {
		perm = fi.Mode().Perm()
	}
	if err := writeFileAtomic(vdfPath, []byte(patched), perm); err != nil {
		return HookResult{}, err
	}

	return res, nil
}

// IsSteamRunning inspects /proc on Linux to detect whether a Steam client process is active.
func IsSteamRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	selfPID := os.Getpid()
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == selfPID {
			continue
		}

		commRaw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "comm"))
		if err == nil {
			comm := strings.TrimSpace(string(commRaw))
			if comm == "steam" || comm == "steam.sh" || comm == "steamwebhelper" {
				return true
			}
		}

		cmdRaw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err == nil && len(cmdRaw) > 0 {
			argv0, _, _ := strings.Cut(string(cmdRaw), "\x00")
			if strings.HasSuffix(argv0, "/ubuntu12_32/steam") || filepath.Base(argv0) == "steam" {
				return true
			}
		}
	}
	return false
}

func writeLocalConfigBackup(vdfPath string, original []byte, now time.Time) (string, error) {
	stamp := now.UTC().Format("20060102-150405")
	backupPath := fmt.Sprintf("%s.solas.%s.bak", vdfPath, stamp)
	if _, err := os.Stat(backupPath); err == nil {
		backupPath = fmt.Sprintf("%s.solas.%s-%d.bak", vdfPath, stamp, now.UnixNano()%1000000)
	}

	if err := writeFileAtomic(backupPath, original, 0o644); err != nil {
		return "", fmt.Errorf("create localconfig.vdf backup: %w", err)
	}
	return backupPath, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".solas-vdf-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename file into place: %w", err)
	}
	cleanup = false
	return nil
}

func splitShellWords(s string) []string {
	var (
		words    []string
		cur      strings.Builder
		inToken  bool
		inSingle bool
		inDouble bool
		escaped  bool
	)

	for i := range len(s) {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		if inDouble {
			switch ch {
			case '"':
				inDouble = false
			case '\\':
				if i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$') {
					escaped = true
				} else {
					cur.WriteByte(ch)
				}
			default:
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}

		switch ch {
		case ' ', '\t', '\n', '\r':
			if inToken {
				words = append(words, cur.String())
				cur.Reset()
				inToken = false
			}
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case '\\':
			escaped = true
			inToken = true
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}

	if inToken {
		words = append(words, cur.String())
	}
	return words
}

func quoteShellWord(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := false
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || strings.ContainsRune(`"'\\;$&|<>()*?[]{}!`, rune(c)) {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return s
	}
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}
