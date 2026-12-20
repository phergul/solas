package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/steam"
)

type completionItem struct {
	value string
	desc  string
}

func filterCompletions(items []completionItem, exclude []string, toComplete string, foldCase bool) ([]string, cobra.ShellCompDirective) {
	prefix := toComplete
	if foldCase {
		prefix = strings.ToLower(prefix)
	}

	out := make([]string, 0, len(items))
	for _, item := range items {
		if len(exclude) > 0 && slices.ContainsFunc(exclude, func(a string) bool {
			if foldCase {
				return strings.EqualFold(a, item.value)
			}
			return a == item.value
		}) {
			continue
		}

		candidate := item.value
		if foldCase {
			candidate = strings.ToLower(candidate)
		}
		if prefix != "" && !strings.HasPrefix(candidate, prefix) {
			continue
		}

		if item.desc != "" {
			out = append(out, fmt.Sprintf("%s\t%s", item.value, item.desc))
		} else {
			out = append(out, item.value)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func completeColorMode(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	items := []completionItem{
		{value: "auto", desc: "enable color when writing to a terminal"},
		{value: "always", desc: "always emit ANSI color codes"},
		{value: "never", desc: "disable ANSI color codes"},
	}
	return filterCompletions(items, nil, toComplete, true)
}

func completeAppID(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var (
		games []steam.Game
		err   error
	)
	if f := cmd.Flags().Lookup("steam-root"); f != nil && strings.TrimSpace(f.Value.String()) != "" {
		games, err = steam.ScanRoot(f.Value.String())
	} else {
		games, err = steam.Scan()
	}
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	items := make([]completionItem, len(games))
	for i, g := range games {
		items[i] = completionItem{value: g.AppID, desc: g.Name}
	}
	return filterCompletions(items, nil, toComplete, false)
}

func completeAvailableShaderPack(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	catClient, err := catalog.DefaultClient()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	idx, err := catClient.Load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	items := make([]completionItem, len(idx.ShaderPacks))
	for i, pack := range idx.ShaderPacks {
		items[i] = completionItem{value: pack.ID, desc: pack.Name}
	}
	return filterCompletions(items, args, toComplete, true)
}

func completeInstalledShaderPack(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	var shadersDir string
	if f := cmd.Flags().Lookup("shaders-dir"); f != nil {
		shadersDir = f.Value.String()
	}
	store, err := openShaderStore(shadersDir)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	installed, err := store.ListInstalled()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	items := make([]completionItem, len(installed))
	for i, pack := range installed {
		items[i] = completionItem{value: pack.ID, desc: pack.Name}
	}
	return filterCompletions(items, args, toComplete, true)
}
