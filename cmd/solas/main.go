package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/runner"
	"github.com/phergul/solas/internal/steam"
	"github.com/phergul/solas/internal/ui"
)

var version = "0.1.0-dev"

type scanOutputEntry struct {
	Game     steam.Game           `json:"game"`
	Analysis inspect.Analysis     `json:"analysis"`
	RenoDX   *catalog.RenoDXMatch `json:"renodx,omitempty"`
}

type previewOutput struct {
	AppID      string               `json:"app_id"`
	Game       *steam.Game          `json:"game,omitempty"`
	Analysis   *inspect.Analysis    `json:"analysis,omitempty"`
	RenoDX     *catalog.RenoDXMatch `json:"renodx,omitempty"`
	Configured bool                 `json:"configured"`
	Config     config.GameConfig    `json:"config"`
	Plan       planner.Plan         `json:"plan"`
	Command    string               `json:"command_preview"`
	DLLChain   string               `json:"dll_chain_summary"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		actions := ui.Actions{
			Scan: func(ctx context.Context) ([]ui.GameEntry, error) {
				return scanLibrary(ctx, "")
			},
			LoadConfig:  config.Load,
			SaveConfig:  config.Save,
			ResetConfig: config.Delete,
			PlayGame:    launchSteamGame,
			HookCommand: func() string { return steam.HookCommand(resolveSolasBin()) },
			AutoHook:    autoHookGame,
			ModStatus:      queryModStatus,
			ApplyMods:      applyGameMods,
			RestoreMods:    restoreGameMods,
			Reanalyze:      inspect.Analyze,
			LoadSettings:   config.LoadSettings,
			SaveSettings:   config.SaveSettings,
			LoadCatalog:    loadCatalogIndex,
			RefreshCatalog: refreshCatalogIndex,
			InspectCache:   inspectDownloadCache,
			ClearCache:     clearDownloadCache,
			OpenPath:       openPath,
		}
		return ui.Run(host.Detect(), actions)
	}

	switch args[0] {
	case "run":
		if err := runner.Run(args[1:]); err != nil {
			if errors.Is(err, runner.ErrUsage) {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
			fmt.Fprintf(os.Stderr, "solas run: %v\n", err)
			return 1
		}
		return 0
	case "preview":
		return runPreview(args[1:])
	case "apply":
		return runApply(args[1:])
	case "restore":
		return runRestore(args[1:])
	case "scan":
		return runScan(args[1:])
	case "-h", "--help", "help":
		printUsageTo(os.Stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Printf("solas %s\n", version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "solas: unknown command or flag %q\n\n", args[0])
		printUsageTo(os.Stderr)
		return 2
	}
}

func runPreview(args []string) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output plan preview as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")
	configDir := fs.String("config-dir", "", "override Solas config directory")

	// Allow <appid> either before or after flags (e.g. `solas preview 1091500 --json`).
	reordered := reorderFlagsFirst(args, fs)
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: solas preview [flags] <appid>")
		return 2
	}
	appID := strings.TrimSpace(fs.Arg(0))

	var (
		store *config.Store
		err   error
	)
	if strings.TrimSpace(*configDir) != "" {
		store = config.NewStore(*configDir)
	} else {
		store, err = config.DefaultStore()
		if err != nil {
			fmt.Fprintf(os.Stderr, "solas preview: %v\n", err)
			return 1
		}
	}

	cfg, configured, err := store.Load(appID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas preview: %v\n", err)
		return 1
	}

	var (
		foundGame   *steam.Game
		analysis    inspect.Analysis
		renodxMatch *catalog.RenoDXMatch
	)
	if games, scanErr := scanGames(*steamRoot); scanErr == nil {
		for i := range games {
			if games[i].AppID == appID {
				g := games[i]
				foundGame = &g
				if a, aErr := inspect.Analyze(g.InstallDir); aErr == nil {
					analysis = a
				}
				break
			}
		}
	}

	if foundGame == nil && !configured {
		fmt.Fprintf(os.Stderr, "solas preview: app %s not found in Steam libraries and has no saved config\n", appID)
		return 1
	}

	if foundGame != nil {
		catIdx := loadRenoDXCatalog(context.Background())
		renodxMatch = matchRenoDXForGame(catIdx, *foundGame, analysis)
		if cfg.Mods.RenoDX && cfg.Mods.RenoDXAddon == "" && renodxMatch != nil {
			cfg.Mods.RenoDXAddon = renodxMatch.AddonName
		}
	}

	plan := planner.Build(cfg, analysis)

	if *asJSON {
		out := previewOutput{
			AppID:      appID,
			Game:       foundGame,
			RenoDX:     renodxMatch,
			Configured: configured,
			Config:     cfg,
			Plan:       plan,
			Command:    plan.CommandPreview(),
			DLLChain:   plan.DLLChainSummary(),
		}
		if foundGame != nil {
			a := analysis
			out.Analysis = &a
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "solas preview: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	printPreview(os.Stdout, appID, foundGame, analysis, renodxMatch, configured, plan)
	return 0
}

func printPreview(w io.Writer, appID string, game *steam.Game, analysis inspect.Analysis, renodxMatch *catalog.RenoDXMatch, configured bool, plan planner.Plan) {
	if game != nil {
		fmt.Fprintf(w, "Game:             %s (AppID %s)\n", game.Name, appID)
		if analysis.TargetDir != "" {
			fmt.Fprintf(w, "Target Dir:       %s\n", analysis.TargetDir)
		}
		if len(analysis.GraphicsAPIs) > 0 {
			fmt.Fprintf(w, "Graphics APIs:    %s (%s)\n", joinGraphicsAPIs(analysis.GraphicsAPIs), analysis.Arch)
		}
		if renodxMatch != nil {
			label := renodxMatch.AddonName
			if renodxMatch.Generic {
				engineLabel := renodxMatch.GameName
				if engineLabel == "" {
					engineLabel = "engine"
				}
				label = fmt.Sprintf("%s (generic %s fallback)", label, engineLabel)
			} else if renodxMatch.Status != "" {
				label = fmt.Sprintf("%s (%s)", label, renodxMatch.Status)
			}
			fmt.Fprintf(w, "RenoDX Match:     %s\n", label)
		} else {
			fmt.Fprintln(w, "RenoDX Match:     None")
		}
		hookStatus := "Not hooked"
		if steam.IsHooked(game.LaunchOptions) {
			hookStatus = "Hooked (" + game.LaunchOptions + ")"
		} else if strings.TrimSpace(game.LaunchOptions) != "" {
			hookStatus = "Not hooked (current: " + game.LaunchOptions + ")"
		}
		fmt.Fprintf(w, "Steam Hook:       %s\n", hookStatus)
	} else {
		fmt.Fprintf(w, "Game:             AppID %s (not installed locally)\n", appID)
	}

	if configured {
		fmt.Fprintln(w, "Config State:     Saved")
	} else {
		fmt.Fprintln(w, "Config State:     Default (unconfigured)")
	}

	fmt.Fprintf(w, "DLL Chain:        %s\n", plan.DLLChainSummary())
	if plan.WineDLLOverrides != "" {
		fmt.Fprintf(w, "WINEDLLOVERRIDES: %s\n", plan.WineDLLOverrides)
	} else {
		fmt.Fprintln(w, "WINEDLLOVERRIDES: None")
	}
	if len(plan.INIEdits) > 0 {
		edits := make([]string, len(plan.INIEdits))
		for i, e := range plan.INIEdits {
			edits[i] = e.File + " (" + e.Summary + ")"
		}
		fmt.Fprintf(w, "Planned INI:      %s\n", strings.Join(edits, "; "))
	}

	if keys := plan.EnvKeys(); len(keys) > 0 {
		fmt.Fprintln(w, "Environment:")
		for _, k := range keys {
			fmt.Fprintf(w, "  %s=%s\n", k, plan.Env[k])
		}
	}

	fmt.Fprintf(w, "Command Preview:  %s\n", plan.CommandPreview())

	if len(plan.Warnings) > 0 {
		fmt.Fprintln(w, "Warnings:")
		for _, warn := range plan.Warnings {
			fmt.Fprintf(w, "  [%s] %s\n", strings.ToUpper(string(warn.Severity)), warn.Message)
		}
	}
}

func runScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output scan results as JSON")
	steamRoot := fs.String("steam-root", "", "explicit Steam root directory to scan")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	entries, err := scanLibrary(context.Background(), *steamRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas scan: %v\n", err)
		return 1
	}

	if *asJSON {
		out := make([]scanOutputEntry, len(entries))
		for i, e := range entries {
			out[i] = scanOutputEntry{
				Game:     e.Game,
				Analysis: e.Analysis,
				RenoDX:   e.RenoDX,
			}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(os.Stderr, "solas scan: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	if len(entries) == 0 {
		fmt.Println("No Steam games found.")
		return 0
	}

	printScanTable(os.Stdout, entries)
	return 0
}

func scanGames(steamRoot string) ([]steam.Game, error) {
	if strings.TrimSpace(steamRoot) != "" {
		return steam.ScanRoot(steamRoot)
	}
	return steam.Scan()
}

func scanLibrary(ctx context.Context, steamRoot string) ([]ui.GameEntry, error) {
	games, err := scanGames(steamRoot)
	if err != nil {
		return nil, err
	}
	if len(games) == 0 {
		return nil, nil
	}

	dirs := make([]string, len(games))
	for i, g := range games {
		dirs[i] = g.InstallDir
	}
	analyses := inspect.AnalyzeAll(ctx, dirs)
	catIdx := loadRenoDXCatalog(ctx)
	matcher := catIdx.NewRenoDXMatcher()

	entries := make([]ui.GameEntry, len(games))
	for i := range games {
		entries[i] = ui.GameEntry{
			Game:     games[i],
			Analysis: analyses[i],
			RenoDX:   matchRenoDXWithMatcher(matcher, games[i], analyses[i]),
		}
	}
	return entries, nil
}

func loadRenoDXCatalog(ctx context.Context) catalog.Index {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	idx, _ := c.LoadOrRefreshRenoDX(refreshCtx)
	return idx
}

func matchRenoDXForGame(idx catalog.Index, game steam.Game, analysis inspect.Analysis) *catalog.RenoDXMatch {
	if analysis.IsNativeLinux || !idx.HasRenoDXData() {
		return nil
	}
	return matchRenoDXWithMatcher(idx.NewRenoDXMatcher(), game, analysis)
}

func matchRenoDXWithMatcher(matcher *catalog.RenoDXMatcher, game steam.Game, analysis inspect.Analysis) *catalog.RenoDXMatch {
	if analysis.IsNativeLinux || !matcher.HasData() {
		return nil
	}
	primaryExe := analysis.PrimaryExe
	if primaryExe == "" {
		primaryExe = analysis.PrimaryRelExe
	}
	m, ok := matcher.Match(catalog.MatchQuery{
		AppID:      game.AppID,
		GameName:   game.Name,
		InstallDir: game.InstallDir,
		PrimaryExe: primaryExe,
		Arch:       analysis.Arch,
		Engine:     analysis.Engine,
	})
	if !ok {
		return nil
	}
	return &m
}

func resolveSolasBin() string {
	if _, err := exec.LookPath("solas"); err == nil {
		return "solas"
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "solas"
}

func launchSteamGame(appID string) error {
	uri := "steam://rungameid/" + strings.TrimSpace(appID)
	var cmd *exec.Cmd
	if path, err := exec.LookPath("xdg-open"); err == nil {
		cmd = exec.Command(path, uri)
	} else if path, err := exec.LookPath("steam"); err == nil {
		cmd = exec.Command(path, uri)
	} else {
		return errors.New("neither xdg-open nor steam found in PATH")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func openPath(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("no path available")
	}
	if _, err := os.Stat(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("path does not exist: %s", target)
		}
		return err
	}
	var cmd *exec.Cmd
	if bin, err := exec.LookPath("xdg-open"); err == nil {
		cmd = exec.Command(bin, target)
	} else if bin, err := exec.LookPath("gio"); err == nil {
		cmd = exec.Command(bin, "open", target)
	} else {
		return errors.New("neither xdg-open nor gio found in PATH")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func loadCatalogIndex() (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	return c.Load()
}

func refreshCatalogIndex(ctx context.Context) (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	return c.Refresh(ctx)
}

func inspectDownloadCache() (fetch.CacheSummary, error) {
	c, err := fetch.DefaultClient()
	if err != nil {
		return fetch.CacheSummary{}, err
	}
	return c.InspectCache()
}

func clearDownloadCache() (int, error) {
	c, err := fetch.DefaultClient()
	if err != nil {
		return 0, err
	}
	return c.ClearCache()
}

func autoHookGame(entry ui.GameEntry) (steam.HookResult, error) {
	vdfPath := strings.TrimSpace(entry.Game.LocalConfigPath)
	if vdfPath == "" && strings.TrimSpace(entry.Game.SteamRoot) != "" {
		paths, err := steam.FindLocalConfigPaths(entry.Game.SteamRoot)
		if err != nil {
			return steam.HookResult{}, err
		}
		if len(paths) > 0 {
			vdfPath = paths[0]
		}
	}
	if vdfPath == "" {
		return steam.HookResult{}, errors.New("no Steam localconfig.vdf found for this installation")
	}
	return steam.HookLocalConfig(vdfPath, entry.Game.AppID, resolveSolasBin())
}

func reorderFlagsFirst(args []string, fs *flag.FlagSet) []string {
	type boolFlag interface {
		IsBoolFlag() bool
	}
	valueFlags := make(map[string]bool)
	fs.VisitAll(func(f *flag.Flag) {
		if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
			return
		}
		valueFlags["-"+f.Name] = true
		valueFlags["--"+f.Name] = true
	})

	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if valueFlags[arg] && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}

func printScanTable(w io.Writer, entries []ui.GameEntry) {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "APPID\tNAME\tARCH\tAPI\tENGINE\tUPSCALERS\tRENODX\tANTI-CHEAT\tEXECUTABLE")
	for _, e := range entries {
		arch := string(e.Analysis.Arch)
		if e.Analysis.IsNativeLinux {
			arch = "Linux"
		}
		if arch == "" {
			arch = "-"
		}

		apis := joinGraphicsAPIs(e.Analysis.GraphicsAPIs)
		engine := string(e.Analysis.Engine)
		if engine == "" || engine == string(inspect.EngineUnknown) {
			engine = "-"
		}
		upscalers := joinUpscalers(e.Analysis.Upscalers)
		renodx := "-"
		if e.RenoDX != nil {
			renodx = e.RenoDX.AddonName
			if e.RenoDX.Generic {
				renodx += " (generic)"
			}
		}
		antiCheat := joinAntiCheat(e.Analysis.AntiCheat)
		exe := e.Analysis.PrimaryRelExe
		if exe == "" {
			exe = "-"
		}

		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.Game.AppID,
			e.Game.Name,
			arch,
			apis,
			engine,
			upscalers,
			renodx,
			antiCheat,
			exe,
		)
	}
	_ = tw.Flush()
}

func joinGraphicsAPIs(apis []inspect.GraphicsAPI) string {
	if len(apis) == 0 {
		return "-"
	}
	parts := make([]string, len(apis))
	for i, a := range apis {
		parts[i] = string(a)
	}
	return strings.Join(parts, ",")
}

func joinUpscalers(upscalers []inspect.Upscaler) string {
	if len(upscalers) == 0 {
		return "-"
	}
	parts := make([]string, len(upscalers))
	for i, u := range upscalers {
		parts[i] = string(u)
	}
	return strings.Join(parts, ",")
}

func joinAntiCheat(acs []inspect.AntiCheat) string {
	if len(acs) == 0 {
		return "-"
	}
	parts := make([]string, len(acs))
	for i, ac := range acs {
		parts[i] = string(ac)
	}
	return strings.Join(parts, ",")
}

func printUsageTo(w *os.File) {
	fmt.Fprintf(w, `Linux-native graphics mod and Steam Proton launch manager

Usage:
  solas                              Launch the GTK4 / Libadwaita GUI
  solas run [--app-id <id>] -- ...   Steam launch wrapper (syscall.Exec)
  solas preview [flags] <appid>      Preview planned DLL chain, env, and command
  solas apply [flags] <appid>        Deploy planned mod DLLs, INIs, and Wine overrides
  solas restore [flags] <appid>      Remove deployed mods and restore backups
  solas scan [flags]                 Scan Steam libraries and inspect game binaries
  solas help                         Show this help message
  solas version                      Print version information

Flags:
  --app-id <id>                      Explicit Steam App ID override (run)
  --json                             Output results as JSON
  --steam-root <path>                Override Steam root directory (scan, preview, apply)
  --config-dir <path>                Override Solas config directory (preview, apply)
  --backup-dir <path>                Override Solas backups directory (apply, restore)
  --cache-dir <path>                 Override Solas downloads cache directory (apply)
  --shaders-dir <path>               Override shared ReShade shaders directory (apply)
  --force                            Allow DLL injection when anti-cheat is detected (apply)
`)
}
