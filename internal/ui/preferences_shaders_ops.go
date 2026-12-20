package ui

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

func (p *PreferencesDialog) startShaderInstall(pack catalog.ShaderPack) {
	if p.shaderBusy || p.actions.InstallShaderPack == nil {
		return
	}
	p.shaderBusy = true
	p.shaderBusyPackID = pack.ID
	gen := p.shaderOpSlot.nextGen()
	progGen := p.shaderProgressSlot.nextGen()
	allPacks := slices.Clone(p.currentCatalog.ShaderPacks)
	p.renderShaders()
	if p.shaderProgress != nil {
		p.shaderProgress.Show(fetch.Progress{
			Stage:         "Installing " + pack.Name,
			Indeterminate: true,
		})
	}

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = fetch.WithProgress(ctx, func(prog fetch.Progress) {
		p.shaderProgressSlot.deliver(progGen, prog)
	})

	go func() {
		installRes, err := p.actions.InstallShaderPack(ctx, pack, allPacks)
		if ctx.Err() != nil {
			return
		}
		var (
			installed    []fetch.InstalledShaderPack
			hasInstalled bool
			listErr      error
		)
		if p.actions.ListInstalledShaders != nil {
			installed, listErr = p.actions.ListInstalledShaders()
			hasInstalled = listErr == nil
		}
		p.shaderOpSlot.deliver(gen, shaderOpResult{
			kind:         shaderOpInstall,
			packID:       pack.ID,
			packName:     pack.Name,
			installed:    installed,
			hasInstalled: hasInstalled,
			listErr:      listErr,
			installRes:   installRes,
			err:          err,
		})
	}()
}

func (p *PreferencesDialog) startShaderRemove(packID, packName string) {
	if p.shaderBusy || p.actions.RemoveShaderPack == nil {
		return
	}
	p.shaderBusy = true
	p.shaderBusyPackID = packID
	gen := p.shaderOpSlot.nextGen()
	p.renderShaders()

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

	go func() {
		removedFiles, err := p.actions.RemoveShaderPack(packID)
		if ctx.Err() != nil {
			return
		}
		var (
			installed    []fetch.InstalledShaderPack
			hasInstalled bool
			listErr      error
		)
		if p.actions.ListInstalledShaders != nil {
			installed, listErr = p.actions.ListInstalledShaders()
			hasInstalled = listErr == nil
		}
		p.shaderOpSlot.deliver(gen, shaderOpResult{
			kind:         shaderOpRemove,
			packID:       packID,
			packName:     packName,
			installed:    installed,
			hasInstalled: hasInstalled,
			listErr:      listErr,
			removedFiles: removedFiles,
			err:          err,
		})
	}()
}

func (p *PreferencesDialog) startShaderUpdateAll() {
	if p.shaderBusy || p.actions.UpdateShaderPacks == nil || len(p.installedShaders) == 0 {
		return
	}
	p.shaderBusy = true
	p.shaderBusyPackID = ""
	gen := p.shaderOpSlot.nextGen()
	progGen := p.shaderProgressSlot.nextGen()
	allPacks := slices.Clone(p.currentCatalog.ShaderPacks)
	p.renderShaders()
	if p.shaderProgress != nil {
		p.shaderProgress.Show(fetch.Progress{
			Stage:         "Updating installed shader packs",
			Indeterminate: true,
		})
	}

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = fetch.WithProgress(ctx, func(prog fetch.Progress) {
		p.shaderProgressSlot.deliver(progGen, prog)
	})

	go func() {
		summary, err := p.actions.UpdateShaderPacks(ctx, allPacks)
		if ctx.Err() != nil {
			return
		}
		var (
			installed    []fetch.InstalledShaderPack
			hasInstalled bool
			listErr      error
		)
		if p.actions.ListInstalledShaders != nil {
			installed, listErr = p.actions.ListInstalledShaders()
			hasInstalled = listErr == nil
		}
		p.shaderOpSlot.deliver(gen, shaderOpResult{
			kind:          shaderOpUpdateAll,
			installed:     installed,
			hasInstalled:  hasInstalled,
			listErr:       listErr,
			updateSummary: summary,
			err:           err,
		})
	}()
}

func (p *PreferencesDialog) cleanup() {
	p.openSlot.invalidate()
	p.openLoading = false
	p.refreshSlot.invalidate()
	p.cacheSlot.invalidate()
	p.shaderOpSlot.invalidate()
	p.shaderProgressSlot.invalidate()
	if p.shaderProgress != nil {
		p.shaderProgress.Hide()
	}
}

func (p *PreferencesDialog) handleShaderOpResult(res shaderOpResult) {
	p.shaderBusy = false
	p.shaderBusyPackID = ""
	p.shaderProgressSlot.invalidate()
	if p.shaderProgress != nil {
		p.shaderProgress.Hide()
	}
	if res.listErr != nil {
		slog.Warn("failed to refresh installed shader packs", "pack_id", res.packID, "err", res.listErr)
	}
	if res.hasInstalled {
		p.installedShaders = res.installed
		if p.onShadersChanged != nil {
			p.onShadersChanged(res.installed)
		}
	}
	p.shaderItems = buildShaderDisplayItems(p.currentCatalog.ShaderPacks, p.installedShaders)
	if p.btnUpdateShaders != nil {
		canUpdate := !p.shaderBusy && len(p.installedShaders) > 0 && p.actions.UpdateShaderPacks != nil
		p.btnUpdateShaders.SetSensitive(canUpdate)
		p.btnUpdateShaders.SetLabel("_Update Installed")
	}
	p.rebuildShaderRows(res.packID)
	p.applyShaderFilter()

	if res.err != nil {
		heading := "Shader Pack Operation Failed"
		summary := "Could not update ReShade shader packs."
		switch res.kind {
		case shaderOpInstall:
			heading = "Shader Pack Install Failed"
			summary = "Could not install " + res.packName + "."
		case shaderOpRemove:
			heading = "Shader Pack Removal Failed"
			summary = "Could not remove " + res.packName + "."
		}
		if p.showErrorOn != nil && p.dialog != nil {
			p.showErrorOn(&p.dialog.Widget, heading, summary, res.err.Error())
		} else {
			p.toast(heading + ": " + res.err.Error())
		}
		return
	}

	if res.listErr != nil {
		p.toast("Shader operation completed, but failed to refresh installed list: " + res.listErr.Error())
		return
	}

	switch res.kind {
	case shaderOpInstall:
		if len(res.installRes) > 1 {
			p.toast(fmt.Sprintf("Installed %s (including required core shaders)", res.packName))
		} else {
			p.toast("Installed " + res.packName)
		}
	case shaderOpRemove:
		p.toast("Removed " + res.packName)
	case shaderOpUpdateAll:
		n := len(res.updateSummary.Updated)
		switch n {
		case 0:
			p.toast("Installed shader packs are already up to date")
		case 1:
			p.toast("Updated 1 shader pack")
		default:
			p.toast(fmt.Sprintf("Updated %d shader packs", n))
		}
	}
}

func buildShaderDisplayItems(catalogPacks []catalog.ShaderPack, installed []fetch.InstalledShaderPack) []shaderDisplayItem {
	instByID := make(map[string]fetch.InstalledShaderPack, len(installed))
	for _, p := range installed {
		instByID[strings.ToLower(p.ID)] = p
	}

	items := make([]shaderDisplayItem, 0, len(catalogPacks)+len(installed))
	seen := make(map[string]bool, len(catalogPacks))

	for _, cp := range catalogPacks {
		key := strings.ToLower(cp.ID)
		seen[key] = true
		var instPtr *fetch.InstalledShaderPack
		if inst, ok := instByID[key]; ok {
			copyInst := inst
			instPtr = &copyInst
		}
		items = append(items, shaderDisplayItem{
			pack:      cp,
			installed: instPtr,
			search:    strings.ToLower(cp.Name + " " + cp.Description + " " + cp.ID),
		})
	}

	for _, inst := range installed {
		key := strings.ToLower(inst.ID)
		if seen[key] {
			continue
		}
		copyInst := inst
		items = append(items, shaderDisplayItem{
			pack: catalog.ShaderPack{
				ID:          inst.ID,
				Name:        inst.Name,
				DownloadURL: inst.DownloadURL,
			},
			installed: &copyInst,
			search:    strings.ToLower(inst.Name + " " + inst.ID),
		})
	}

	slices.SortFunc(items, func(a, b shaderDisplayItem) int {
		if c := cmp.Compare(shaderSortTier(a), shaderSortTier(b)); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.pack.Name), strings.ToLower(b.pack.Name))
	})
	return items
}

func shaderSortTier(item shaderDisplayItem) int {
	switch {
	case item.pack.Required:
		return 0
	case item.installed != nil:
		return 1
	case item.pack.EnabledByDefault:
		return 2
	default:
		return 3
	}
}

func formatShaderPackSubtitle(item shaderDisplayItem) string {
	desc := strings.TrimSpace(item.pack.Description)
	if item.installed != nil {
		status := fmt.Sprintf("Installed (%d files)", len(item.installed.Files))
		if len(item.installed.Files) == 1 {
			status = "Installed (1 file)"
		}
		if desc != "" {
			return status + ": " + desc
		}
		return status
	}
	if desc != "" {
		return desc
	}
	return strings.TrimSpace(item.pack.RepositoryURL)
}
