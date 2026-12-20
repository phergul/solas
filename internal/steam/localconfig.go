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

	"github.com/phergul/solas/internal/config"
)

// ErrSteamRunning is returned when refusing to patch localconfig.vdf while Steam is active.
var ErrSteamRunning = errors.New("Steam is currently running; close Steam before modifying localconfig.vdf")

// HookResult reports the outcome of a surgical localconfig.vdf hook or unhook operation.
type HookResult struct {
	VDFPath         string `json:"vdf_path"`
	BackupPath      string `json:"backup_path,omitempty"`
	Changed         bool   `json:"changed"`
	PreviousOptions string `json:"previous_options,omitempty"`
	NewOptions      string `json:"new_options,omitempty"`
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
	userdataDir := filepath.Join(steamRoot, "userdata")
	entries, err := os.ReadDir(userdataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	type timedPath struct {
		path    string
		modTime time.Time
	}
	items := make([]timedPath, 0, len(entries))
	for _, entry := range entries {
		accountDir := entry.Name()
		if accountDir == "0" || strings.EqualFold(accountDir, "anonymous") {
			continue
		}
		p := filepath.Join(userdataDir, accountDir, "config", "localconfig.vdf")
		fi, statErr := os.Stat(p)
		if statErr != nil || fi.IsDir() {
			continue
		}
		items = append(items, timedPath{path: p, modTime: fi.ModTime()})
	}
	if len(items) == 0 {
		return nil, nil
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

// readAllLaunchOptions loads LaunchOptions from the active (most recently modified readable)
// localconfig.vdf under steamRoot so games are never bound to a different Steam account's file.
func readAllLaunchOptions(steamRoot string) (map[string]launchOptEntry, string) {
	paths, err := FindLocalConfigPaths(steamRoot)
	if err != nil || len(paths) == 0 {
		return nil, ""
	}

	firstPath := paths[0]
	for _, p := range paths {
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			continue
		}
		parsed, parseErr := readAllLaunchOptionsContent(string(raw))
		if parseErr != nil {
			continue
		}
		out := make(map[string]launchOptEntry, len(parsed))
		for appID, opts := range parsed {
			out[appID] = launchOptEntry{options: opts, vdfPath: p}
		}
		return out, p
	}
	return nil, firstPath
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
		return "", p, nil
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
	return config.QuoteShellWord(bin) + " run --"
}

// HookCommand returns the standalone Steam Launch Options hook command (`solas run -- %command%`).
func HookCommand(solasBin string) string {
	return FormatHookPrefix(solasBin) + " %command%"
}

// IsHooked reports whether a Steam LaunchOptions string is cleanly set to `<solas> run -- %command%`.
func IsHooked(launchOptions string) bool {
	words := config.SplitShellWords(launchOptions)
	return len(words) == 4 &&
		strings.EqualFold(filepath.Base(words[0]), "solas") &&
		words[1] == "run" &&
		words[2] == "--" &&
		words[3] == "%command%"
}

// HookLaunchOptions replaces existing Steam LaunchOptions with a clean `<solas> run -- %command%` hook,
// updating the binary path when an explicit solasBin path differs from the existing hook.
func HookLaunchOptions(existing, solasBin string) string {
	bin := strings.TrimSpace(solasBin)
	want := HookCommand(bin)
	if IsHooked(existing) {
		if bin == "" || strings.EqualFold(bin, "solas") || strings.TrimSpace(existing) == want {
			return existing
		}
	}
	return want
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
	return mutateLocalConfigWithOptions(vdfPath, opts, func(content string) (string, bool, string, string, error) {
		return PatchLocalConfigContent(content, appID, solasBin)
	})
}

// UnhookLocalConfig backs up vdfPath and surgically removes a Solas LaunchOptions hook for appID,
// restoring restoreOptions (or clearing LaunchOptions when restoreOptions is empty).
// Refuses to write while Steam is running.
func UnhookLocalConfig(vdfPath, appID, restoreOptions string) (HookResult, error) {
	return UnhookLocalConfigWithOptions(vdfPath, appID, restoreOptions, HookOptions{
		SteamRunningCheck: IsSteamRunning,
		Now:               time.Now,
	})
}

// UnhookLocalConfigWithOptions performs UnhookLocalConfig with injectable safety/clock hooks.
func UnhookLocalConfigWithOptions(vdfPath, appID, restoreOptions string, opts HookOptions) (HookResult, error) {
	return mutateLocalConfigWithOptions(vdfPath, opts, func(content string) (string, bool, string, string, error) {
		return UnpatchLocalConfigContent(content, appID, restoreOptions)
	})
}

func mutateLocalConfigWithOptions(
	vdfPath string,
	opts HookOptions,
	patchFn func(content string) (patched string, changed bool, prevOpts string, newOpts string, err error),
) (HookResult, error) {
	checkRunning := opts.SteamRunningCheck
	if checkRunning == nil {
		checkRunning = IsSteamRunning
	}
	if checkRunning() {
		return HookResult{}, ErrSteamRunning
	}

	targetPath := vdfPath
	if resolved, evalErr := filepath.EvalSymlinks(vdfPath); evalErr == nil && resolved != "" {
		targetPath = resolved
	}

	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return HookResult{}, fmt.Errorf("read localconfig.vdf: %w", err)
	}

	patched, changed, prevOpts, newOpts, err := patchFn(string(raw))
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

	perm := os.FileMode(0o644)
	if fi, statErr := os.Stat(targetPath); statErr == nil {
		perm = fi.Mode().Perm()
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	// Clamp backup permissions to owner-only read/write (localconfig.vdf may contain user tokens).
	backupPerm := perm & 0o600
	if backupPerm == 0 {
		backupPerm = 0o600
	}
	backupPath, err := writeLocalConfigBackup(targetPath, raw, nowFn(), backupPerm)
	if err != nil {
		return HookResult{}, err
	}
	res.BackupPath = backupPath

	// Re-check immediately before commit to narrow the Steam-launch TOCTOU window.
	if checkRunning() {
		return HookResult{}, ErrSteamRunning
	}

	if err := config.WriteFileAtomic(targetPath, []byte(patched), perm); err != nil {
		return HookResult{}, err
	}

	return res, nil
}

// IsSteamRunning inspects /proc on Linux to detect whether a Steam client process is active.
// Fails closed (returns true) when /proc cannot be read.
func IsSteamRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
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

func writeLocalConfigBackup(vdfPath string, original []byte, now time.Time, perm os.FileMode) (string, error) {
	if perm == 0 {
		perm = 0o600
	}
	stamp := now.UTC().Format("20060102-150405")
	candidates := make([]string, 0, 12)
	candidates = append(candidates, fmt.Sprintf("%s.solas.%s.bak", vdfPath, stamp))
	for i := 1; i <= 10; i++ {
		candidates = append(candidates, fmt.Sprintf("%s.solas.%s-%d.bak", vdfPath, stamp, i))
	}

	for _, backupPath := range candidates {
		f, err := os.OpenFile(backupPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", fmt.Errorf("create localconfig.vdf backup: %w", err)
		}
		if err := writeAndCloseBackup(f, original); err != nil {
			_ = os.Remove(backupPath)
			return "", fmt.Errorf("create localconfig.vdf backup: %w", err)
		}
		return backupPath, nil
	}

	f, err := os.CreateTemp(filepath.Dir(vdfPath), filepath.Base(vdfPath)+".solas."+stamp+"-*.bak")
	if err != nil {
		return "", fmt.Errorf("create localconfig.vdf backup: %w", err)
	}
	backupPath := f.Name()
	_ = f.Chmod(perm)
	if err := writeAndCloseBackup(f, original); err != nil {
		_ = os.Remove(backupPath)
		return "", fmt.Errorf("create localconfig.vdf backup: %w", err)
	}
	return backupPath, nil
}

func writeAndCloseBackup(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
