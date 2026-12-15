package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/fetch"
)

type shaderOpKind int

const (
	shaderOpInstall shaderOpKind = iota + 1
	shaderOpRemove
	shaderOpUpdateAll
)

type shaderOpResult struct {
	kind          shaderOpKind
	packID        string
	packName      string
	installed     []fetch.InstalledShaderPack
	hasInstalled  bool
	listErr       error
	installRes    []fetch.ShaderInstallResult
	removedFiles  int
	updateSummary fetch.ShaderUpdateSummary
	err           error
}

type shaderDisplayItem struct {
	pack      catalog.ShaderPack
	installed *fetch.InstalledShaderPack
	search    string
}

type shaderRowAction struct {
	remove bool
	pack   catalog.ShaderPack
}

func (p *PreferencesDialog) initShadersTab(builder *gtk.Builder) {
	p.rowShadersLocation = getActionRow(builder, "row_shaders_location")
	p.btnOpenShadersDir = getButton(builder, "btn_open_shaders_dir")
	p.btnUpdateShaders = getButton(builder, "btn_update_shaders")
	p.btnRefreshShaders = getButton(builder, "btn_refresh_shaders")
	if obj := builder.GetObject("shaders_search"); obj != nil {
		p.shadersSearch = gtk.SearchEntryNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("shaders_stack"); obj != nil {
		p.shadersStack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("shaders_list"); obj != nil {
		p.shadersList = gtk.ListBoxNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("shaders_empty"); obj != nil {
		p.shadersEmpty = adw.StatusPageNewFromInternalPtr(obj.GoPointer())
	}

	p.shaderRowActions = make(map[uintptr]shaderRowAction)
	p.shaderRowButtons = make(map[string]*gtk.Button)
	p.shaderOpSlot.init(p.handleShaderOpResult)
	p.cbRemoveRequiredResponse = func(_ adw.AlertDialog, response string) {
		pack := p.pendingRemoveRequiredPack
		p.removeRequiredDialog = nil
		p.pendingRemoveRequiredPack = catalog.ShaderPack{}
		if response == "remove" && pack.ID != "" {
			p.startShaderRemove(pack.ID, pack.Name)
		}
	}
}

func (p *PreferencesDialog) wireShaderSignals() {
	if p.btnOpenShadersDir != nil {
		p.cbOpenShadersClicked = func(_ gtk.Button) {
			if p.actions.OpenPath == nil || p.shadersDir == "" {
				return
			}
			if err := p.actions.OpenPath(p.shadersDir); err != nil {
				p.toast("Failed to open folder: " + err.Error())
			}
		}
		p.btnOpenShadersDir.ConnectClicked(&p.cbOpenShadersClicked)
	}

	if p.btnUpdateShaders != nil {
		p.cbUpdateShadersClicked = func(_ gtk.Button) {
			p.startShaderUpdateAll()
		}
		p.btnUpdateShaders.ConnectClicked(&p.cbUpdateShadersClicked)
	}

	if p.btnRefreshShaders != nil {
		p.cbRefreshShadersClicked = func(_ gtk.Button) {
			p.startCatalogRefresh(true)
		}
		p.btnRefreshShaders.ConnectClicked(&p.cbRefreshShadersClicked)
	}

	if p.shadersSearch != nil {
		p.cbShadersSearchChanged = func(_ gtk.SearchEntry) {
			p.applyShaderFilter()
		}
		p.shadersSearch.ConnectSearchChanged(&p.cbShadersSearchChanged)
	}

	p.cbShaderRowClicked = func(btn gtk.Button) {
		act, ok := p.shaderRowActions[btn.GoPointer()]
		if !ok {
			return
		}
		if act.remove {
			if act.pack.Required && p.dialog != nil {
				p.confirmRemoveRequiredShader(act.pack)
				return
			}
			p.startShaderRemove(act.pack.ID, act.pack.Name)
		} else {
			p.startShaderInstall(act.pack)
		}
	}
}

func (p *PreferencesDialog) confirmRemoveRequiredShader(pack catalog.ShaderPack) {
	if p.removeRequiredDialog != nil || p.dialog == nil {
		return
	}
	body := fmt.Sprintf(
		"%s provides core headers required by other ReShade shader packs. Removing it may cause other installed shaders to fail to compile. Remove anyway?",
		pack.Name,
	)
	dlg := adw.NewAlertDialog("Remove Required Shader Pack?", body)
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("remove", "Remove")
	dlg.SetResponseAppearance("remove", adw.ResponseDestructiveValue)
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	p.removeRequiredDialog = dlg
	p.pendingRemoveRequiredPack = pack
	dlg.ConnectResponse(&p.cbRemoveRequiredResponse)
	dlg.Present(&p.dialog.Widget)
}

func (p *PreferencesDialog) reloadShaders() {
	if p.actions.ShadersDir != nil {
		p.shadersDir = strings.TrimSpace(p.actions.ShadersDir())
	}
	if p.actions.ListInstalledShaders != nil {
		if installed, err := p.actions.ListInstalledShaders(); err == nil {
			p.installedShaders = installed
		}
	}
	p.renderShaders()
}

func (p *PreferencesDialog) renderShaders() {
	dir := p.shadersDir
	if dir == "" {
		dir = "~/.local/share/solas/shaders"
	}
	if p.rowShadersLocation != nil {
		p.rowShadersLocation.SetSubtitle(dir)
	}
	if p.btnOpenShadersDir != nil {
		p.btnOpenShadersDir.SetSensitive(p.actions.OpenPath != nil && p.shadersDir != "")
	}
	if p.btnUpdateShaders != nil {
		canUpdate := !p.shaderBusy && len(p.installedShaders) > 0 && p.actions.UpdateShaderPacks != nil
		p.btnUpdateShaders.SetSensitive(canUpdate)
		if p.shaderBusy && p.shaderBusyPackID == "" {
			p.btnUpdateShaders.SetLabel("Updating…")
		} else {
			p.btnUpdateShaders.SetLabel("_Update Installed")
		}
	}

	p.shaderItems = buildShaderDisplayItems(p.currentCatalog.ShaderPacks, p.installedShaders)
	p.rebuildShaderRows("")
	p.applyShaderFilter()
}

func (p *PreferencesDialog) rebuildShaderRows(focusPackID string) {
	if p.shadersList == nil {
		return
	}
	p.shadersList.RemoveAll()
	clear(p.shaderRows)
	if p.shaderRowActions == nil {
		p.shaderRowActions = make(map[uintptr]shaderRowAction, len(p.shaderItems))
	} else {
		clear(p.shaderRowActions)
	}
	if p.shaderRowButtons == nil {
		p.shaderRowButtons = make(map[string]*gtk.Button, len(p.shaderItems))
	} else {
		clear(p.shaderRowButtons)
	}
	p.shaderRows = make([]*adw.ActionRow, len(p.shaderItems))

	for i, item := range p.shaderItems {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetSubtitleLines(2)

		title := item.pack.Name
		if item.pack.Required {
			title += " (Required)"
		}
		row.SetTitle(title)
		row.SetSubtitle(formatShaderPackSubtitle(item))

		isBusyThis := p.shaderBusy && (p.shaderBusyPackID == "" || strings.EqualFold(p.shaderBusyPackID, item.pack.ID))
		if isBusyThis && (p.shaderBusyPackID != "" || item.installed != nil) {
			spinner := adw.NewSpinner()
			spinner.SetSizeRequest(18, 18)
			spinner.SetValign(gtk.AlignCenterValue)
			row.AddSuffix(&spinner.Widget)
		} else if item.installed != nil {
			btn := gtk.NewButtonWithLabel("Remove")
			btn.SetValign(gtk.AlignCenterValue)
			btn.SetSensitive(!p.shaderBusy && p.actions.RemoveShaderPack != nil)
			btn.SetTooltipText("Remove installed files for " + item.pack.Name)
			p.shaderRowActions[btn.GoPointer()] = shaderRowAction{remove: true, pack: item.pack}
			p.shaderRowButtons[strings.ToLower(item.pack.ID)] = btn
			btn.ConnectClicked(&p.cbShaderRowClicked)
			row.AddSuffix(&btn.Widget)
		} else {
			btn := gtk.NewButtonWithLabel("Install")
			btn.SetValign(gtk.AlignCenterValue)
			btn.SetSensitive(!p.shaderBusy && p.actions.InstallShaderPack != nil && item.pack.DownloadURL != "")
			btn.SetTooltipText("Download and install " + item.pack.Name)
			p.shaderRowActions[btn.GoPointer()] = shaderRowAction{remove: false, pack: item.pack}
			p.shaderRowButtons[strings.ToLower(item.pack.ID)] = btn
			btn.ConnectClicked(&p.cbShaderRowClicked)
			row.AddSuffix(&btn.Widget)
		}

		p.shadersList.Append(&row.Widget)
		p.shaderRows[i] = row
	}

	if focusPackID != "" {
		if btn := p.shaderRowButtons[strings.ToLower(focusPackID)]; btn != nil {
			btn.GrabFocus()
		}
	}
}

func (p *PreferencesDialog) applyShaderFilter() {
	if p.shadersStack == nil {
		return
	}
	if p.refreshing && len(p.shaderItems) == 0 {
		p.shadersStack.SetVisibleChildName("loading")
		return
	}
	query := ""
	if p.shadersSearch != nil {
		query = strings.ToLower(strings.TrimSpace(p.shadersSearch.GetText()))
	}

	visible := 0
	for i, item := range p.shaderItems {
		matches := query == "" || strings.Contains(item.search, query)
		if i < len(p.shaderRows) && p.shaderRows[i] != nil {
			p.shaderRows[i].SetVisible(matches)
		}
		if matches {
			visible++
		}
	}

	if visible == 0 {
		if p.shadersEmpty != nil {
			if len(p.shaderItems) == 0 {
				p.shadersEmpty.SetTitle("No Shader Packs")
				p.shadersEmpty.SetDescription("Click Refresh to fetch shader packs from ReShade EffectPackages.ini.")
			} else {
				p.shadersEmpty.SetTitle("No Matching Shader Packs")
				p.shadersEmpty.SetDescription("Try a different shader pack name or keyword.")
			}
		}
		p.shadersStack.SetVisibleChildName("empty")
		return
	}
	p.shadersStack.SetVisibleChildName("list")
}

func (p *PreferencesDialog) startShaderInstall(pack catalog.ShaderPack) {
	if p.shaderBusy || p.actions.InstallShaderPack == nil {
		return
	}
	p.shaderBusy = true
	p.shaderBusyPackID = pack.ID
	gen := p.shaderOpSlot.nextGen()
	allPacks := slices.Clone(p.currentCatalog.ShaderPacks)
	p.renderShaders()

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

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
	allPacks := slices.Clone(p.currentCatalog.ShaderPacks)
	p.renderShaders()

	ctx := p.appCtx
	if ctx == nil {
		ctx = context.Background()
	}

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

func (p *PreferencesDialog) handleShaderOpResult(res shaderOpResult) {
	p.shaderBusy = false
	p.shaderBusyPackID = ""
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
