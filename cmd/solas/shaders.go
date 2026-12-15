package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
)

type shaderPackListItem struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	RepositoryURL string    `json:"repository_url,omitempty"`
	Required      bool      `json:"required,omitempty"`
	Installed     bool      `json:"installed"`
	FileCount     int       `json:"file_count,omitempty"`
	InstalledAt   time.Time `json:"installed_at,omitzero"`
}

func runShaders(args []string) int {
	if len(args) == 0 {
		return runShadersList(nil)
	}
	switch args[0] {
	case "list", "ls":
		return runShadersList(args[1:])
	case "install", "add":
		return runShadersInstall(args[1:])
	case "remove", "rm", "uninstall":
		return runShadersRemove(args[1:])
	case "update", "upgrade":
		return runShadersUpdate(args[1:])
	case "-h", "--help", "help":
		printShadersUsage(os.Stdout)
		return 0
	default:
		if strings.HasPrefix(args[0], "-") {
			return runShadersList(args)
		}
		fmt.Fprintf(os.Stderr, "solas shaders: unknown subcommand %q\n\n", args[0])
		printShadersUsage(os.Stderr)
		return 2
	}
}

func runShadersList(args []string) int {
	fs := flag.NewFlagSet("shaders list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output shader packs as JSON")
	installedOnly := fs.Bool("installed", false, "show only installed shader packs")
	refresh := fs.Bool("refresh", false, "refresh EffectPackages.ini from upstream")
	shadersDir := fs.String("shaders-dir", "", "override shared ReShade shaders directory")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "solas shaders list: unexpected argument %q\nusage: solas shaders list [flags]\n", fs.Arg(0))
		return 2
	}

	ctx, stop := cliContext()
	defer stop()

	store, err := openShaderStore(*shadersDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders: %v\n", err)
		return 1
	}
	installed, err := store.ListInstalled()
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders: %v\n", err)
		return 1
	}
	installedByID := make(map[string]fetch.InstalledShaderPack, len(installed))
	for _, p := range installed {
		installedByID[strings.ToLower(p.ID)] = p
	}

	var catalogPacks []catalog.ShaderPack
	if *installedOnly {
		if *refresh {
			if idx, catErr := loadShaderCatalog(ctx, true); catErr == nil || idx.HasShaderPacksData() {
				catalogPacks = idx.ShaderPacks
			} else {
				slog.Warn("failed to refresh shader catalog for --installed", "err", catErr)
			}
		} else if catClient, catErr := catalog.DefaultClient(); catErr == nil {
			if idx, loadErr := catClient.Load(); loadErr == nil {
				catalogPacks = idx.ShaderPacks
			}
		}
	} else {
		idx, err := loadShaderCatalog(ctx, *refresh)
		if err != nil && !idx.HasShaderPacksData() {
			fmt.Fprintf(os.Stderr, "solas shaders: load shader catalog: %v\n", err)
			return 1
		}
		catalogPacks = idx.ShaderPacks
	}

	var items []shaderPackListItem
	seen := make(map[string]bool)
	for _, cp := range catalogPacks {
		key := strings.ToLower(cp.ID)
		inst, ok := installedByID[key]
		if *installedOnly && !ok {
			continue
		}
		seen[key] = true
		items = append(items, shaderPackListItem{
			ID:            cp.ID,
			Name:          cp.Name,
			Description:   cp.Description,
			RepositoryURL: cp.RepositoryURL,
			Required:      cp.Required,
			Installed:     ok,
			FileCount:     len(inst.Files),
			InstalledAt:   inst.InstalledAt,
		})
	}
	for _, inst := range installed {
		key := strings.ToLower(inst.ID)
		if seen[key] {
			continue
		}
		items = append(items, shaderPackListItem{
			ID:          inst.ID,
			Name:        inst.Name,
			Installed:   true,
			FileCount:   len(inst.Files),
			InstalledAt: inst.InstalledAt,
		})
	}

	if *asJSON {
		out := struct {
			ShadersDir string               `json:"shaders_dir"`
			Packs      []shaderPackListItem `json:"packs"`
		}{
			ShadersDir: store.Dir,
			Packs:      items,
		}
		if err := writeJSON(os.Stdout, out); err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	if len(items) == 0 {
		if *installedOnly {
			fmt.Println("No ReShade shader packs installed.")
		} else {
			fmt.Println("No ReShade shader packs available.")
		}
		return 0
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tNAME")
	for _, item := range items {
		status := "available"
		if item.Installed {
			status = fmt.Sprintf("installed (%d files)", item.FileCount)
		}
		name := item.Name
		if item.Required {
			name += " [required]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", item.ID, status, name)
	}
	_ = tw.Flush()
	return 0
}

func runShadersInstall(args []string) int {
	fs := flag.NewFlagSet("shaders install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output install results as JSON")
	refresh := fs.Bool("refresh", false, "refresh EffectPackages.ini before resolving packs")
	shadersDir := fs.String("shaders-dir", "", "override shared ReShade shaders directory")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: solas shaders install [flags] <pack>...")
		return 2
	}

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	store, err := openShaderStore(*shadersDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders install: %v\n", err)
		return 1
	}

	ctx, stop := cliContext()
	defer stop()
	idx, err := loadShaderCatalog(ctx, *refresh)
	if err != nil && !idx.HasShaderPacksData() {
		fmt.Fprintf(os.Stderr, "solas shaders install: load shader catalog: %v\n", err)
		return 1
	}

	var (
		allResults []fetch.ShaderInstallResult
		seenPacks  = make(map[string]bool)
		resIdxByID = make(map[string]int)
	)
	for _, query := range fs.Args() {
		pack, ok := idx.FindShaderPack(query)
		if !ok {
			fmt.Fprintf(os.Stderr, "solas shaders install: unknown shader pack %q (run 'solas shaders list' to see available packs)\n", query)
			return 1
		}
		packKey := strings.ToLower(pack.ID)
		if seenPacks[packKey] {
			continue
		}
		seenPacks[packKey] = true

		results, err := store.InstallWithRequired(ctx, pack, idx.ShaderPacks)
		if err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders install: %s: %v\n", pack.Name, err)
			return 1
		}
		for _, r := range results {
			rk := strings.ToLower(r.Pack.ID)
			if existingIdx, dup := resIdxByID[rk]; dup {
				if r.Changed {
					allResults[existingIdx] = r
				}
				continue
			}
			resIdxByID[rk] = len(allResults)
			allResults = append(allResults, r)
		}
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, allResults); err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders install: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	for _, res := range allResults {
		if res.Changed {
			fmt.Printf("Installed %s (%d files)\n", res.Pack.Name, len(res.Pack.Files))
		} else {
			fmt.Printf("Already up to date: %s (%d files)\n", res.Pack.Name, len(res.Pack.Files))
		}
	}
	return 0
}

func runShadersRemove(args []string) int {
	fs := flag.NewFlagSet("shaders remove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output removal results as JSON")
	shadersDir := fs.String("shaders-dir", "", "override shared ReShade shaders directory")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: solas shaders remove [flags] <pack>...")
		return 2
	}

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	store, err := openShaderStore(*shadersDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders remove: %v\n", err)
		return 1
	}

	installed, err := store.ListInstalled()
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders remove: %v\n", err)
		return 1
	}

	type removeResult struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		RemovedFiles int    `json:"removed_files"`
	}
	var results []removeResult
	seenIDs := make(map[string]bool)

	for _, query := range fs.Args() {
		targetID := strings.TrimSpace(query)
		targetName := targetID
		for _, inst := range installed {
			if strings.EqualFold(inst.ID, targetID) || strings.EqualFold(inst.Name, targetID) {
				targetID = inst.ID
				targetName = inst.Name
				break
			}
		}
		key := strings.ToLower(targetID)
		if seenIDs[key] {
			continue
		}
		seenIDs[key] = true

		removed, err := store.Remove(targetID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders remove: %v\n", err)
			return 1
		}
		results = append(results, removeResult{
			ID:           targetID,
			Name:         targetName,
			RemovedFiles: removed,
		})
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, results); err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders remove: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	for _, r := range results {
		fmt.Printf("Removed %s (%d files)\n", r.Name, r.RemovedFiles)
	}
	return 0
}

func runShadersUpdate(args []string) int {
	fs := flag.NewFlagSet("shaders update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "output update summary as JSON")
	refresh := fs.Bool("refresh", true, "refresh EffectPackages.ini before updating")
	shadersDir := fs.String("shaders-dir", "", "override shared ReShade shaders directory")

	if err := fs.Parse(reorderFlagsFirst(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "solas shaders update: unexpected argument %q\nusage: solas shaders update [flags]\n", fs.Arg(0))
		return 2
	}

	_, cleanupLog, _ := config.InitLogging(config.LogOptions{MirrorStderr: false})
	defer cleanupLog()

	store, err := openShaderStore(*shadersDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders update: %v\n", err)
		return 1
	}

	ctx, stop := cliContext()
	defer stop()
	idx, catErr := loadShaderCatalog(ctx, *refresh)
	if catErr != nil {
		slog.Warn("failed to refresh shader catalog during update", "err", catErr)
		if !*asJSON {
			fmt.Fprintf(os.Stderr, "solas shaders update: warning: catalog refresh failed (%v); using installed metadata\n", catErr)
		}
	}
	summary, err := store.UpdateAll(ctx, idx.ShaderPacks)
	if err != nil {
		fmt.Fprintf(os.Stderr, "solas shaders update: %v\n", err)
		return 1
	}

	if *asJSON {
		if err := writeJSON(os.Stdout, summary); err != nil {
			fmt.Fprintf(os.Stderr, "solas shaders update: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	if len(summary.Updated) == 0 && len(summary.Unchanged) == 0 {
		fmt.Println("No ReShade shader packs installed.")
		return 0
	}
	for _, p := range summary.Updated {
		fmt.Printf("Updated %s (%d files)\n", p.Name, len(p.Files))
	}
	if len(summary.Updated) == 0 {
		fmt.Printf("All %d installed shader packs are already up to date.\n", len(summary.Unchanged))
	}
	return 0
}

func openShaderStore(shadersDir string) (*fetch.ShaderStore, error) {
	if d := strings.TrimSpace(shadersDir); d != "" {
		return fetch.NewShaderStore(d), nil
	}
	return fetch.DefaultShaderStore()
}

func loadShaderCatalog(ctx context.Context, forceRefresh bool) (catalog.Index, error) {
	c, err := catalog.DefaultClient()
	if err != nil {
		return catalog.Index{}, err
	}
	if forceRefresh {
		return c.Refresh(ctx)
	}
	return c.LoadOrRefreshShaderPacks(ctx)
}

func printShadersUsage(w io.Writer) {
	fmt.Fprintf(w, `Manage shared ReShade shader packs (~/.local/share/solas/shaders/)

Usage:
  solas shaders list [flags]               List available and installed shader packs
  solas shaders install [flags] <pack>...  Install one or more shader packs
  solas shaders remove [flags] <pack>...   Remove one or more installed shader packs
  solas shaders update [flags]             Update all installed shader packs

Flags:
  --json                                   Output results as JSON
  --installed                              Show only installed shader packs (list)
  --refresh                                Refresh upstream EffectPackages.ini
  --shaders-dir <path>                     Override shared ReShade shaders directory
`)
}
