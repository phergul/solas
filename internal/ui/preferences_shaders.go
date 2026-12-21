package ui

import (
	"fmt"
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

type shaderRowWidget struct {
	packID        string
	row           *adw.ActionRow
	installedPill *gtk.Label
	stack         *gtk.Stack
	btn           *gtk.Button
}

func (p *PreferencesDialog) initShadersTab(builder *gtk.Builder) {
	p.rowShadersLocation = getActionRow(builder, "row_shaders_location")
	p.btnOpenShadersDir = getButton(builder, "btn_open_shaders_dir")
	p.btnUpdateShaders = getButton(builder, "btn_update_shaders")
	p.btnRefreshShaders = getButton(builder, "btn_refresh_shaders")
	p.refreshShadersStack = getWidget(builder, "refresh_shaders_stack", gtk.StackNewFromInternalPtr)
	p.shadersSearch = getWidget(builder, "shaders_search", gtk.SearchEntryNewFromInternalPtr)
	p.shadersStack = getWidget(builder, "shaders_stack", gtk.StackNewFromInternalPtr)
	p.shadersList = getWidget(builder, "shaders_list", gtk.ListBoxNewFromInternalPtr)
	p.shadersEmpty = getWidget(builder, "shaders_empty", adw.StatusPageNewFromInternalPtr)
	p.shaderProgress = newProgressView(builder, "shaders_progress_revealer", "shaders_progress_bar", "shaders_progress_label")

	p.shaderRowActions = make(map[uintptr]shaderRowAction)
	p.shaderRowButtons = make(map[string]*gtk.Button)
	p.shaderOpSlot.init(p.handleShaderOpResult)
	p.shaderProgressSlot.init(func(prog fetch.Progress) {
		if p.shaderBusy && p.shaderProgress != nil {
			p.shaderProgress.Show(prog)
		}
	})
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
			var err error
			if p.actions.OpenShadersDir != nil {
				err = p.actions.OpenShadersDir()
			} else if p.actions.OpenPath != nil && p.shadersDir != "" {
				err = p.actions.OpenPath(p.shadersDir)
			} else {
				return
			}
			if err != nil {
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
	dlg := newConfirmDialog("Remove Required Shader Pack?", body, "remove", "Remove", adw.ResponseDestructiveValue, nil)

	p.removeRequiredDialog = dlg
	p.pendingRemoveRequiredPack = pack
	dlg.ConnectResponse(&p.cbRemoveRequiredResponse)
	dlg.Present(&p.dialog.Widget)
}

func (p *PreferencesDialog) renderShaders() {
	dir := p.shadersDir
	if dir == "" {
		if p.openLoading {
			dir = "Loading…"
		} else {
			dir = "Unavailable"
		}
	}
	if p.rowShadersLocation != nil {
		p.rowShadersLocation.SetSubtitle(dir)
	}
	if p.btnOpenShadersDir != nil {
		canOpen := p.actions.OpenShadersDir != nil || (p.actions.OpenPath != nil && p.shadersDir != "")
		p.btnOpenShadersDir.SetSensitive(canOpen)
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
	if p.shaderRowActions == nil {
		p.shaderRowActions = make(map[uintptr]shaderRowAction, len(p.shaderItems))
	}
	if p.shaderRowButtons == nil {
		p.shaderRowButtons = make(map[string]*gtk.Button, len(p.shaderItems))
	}

	if p.shaderRowOrderMatches() {
		for i, item := range p.shaderItems {
			p.updateShaderRow(&p.shaderRows[i], item)
		}
	} else {
		p.shadersList.RemoveAll()
		clear(p.shaderRows)
		clear(p.shaderRowActions)
		clear(p.shaderRowButtons)
		p.shaderRows = make([]shaderRowWidget, len(p.shaderItems))

		for i, item := range p.shaderItems {
			rw := p.buildShaderRow(item)
			p.shadersList.Append(&rw.row.Widget)
			p.shaderRows[i] = rw
		}
	}

	if focusPackID != "" {
		if btn := p.shaderRowButtons[strings.ToLower(focusPackID)]; btn != nil && btn.GetSensitive() {
			btn.GrabFocus()
		}
	}
}

func (p *PreferencesDialog) shaderRowOrderMatches() bool {
	if len(p.shaderRows) != len(p.shaderItems) {
		return false
	}
	for i, item := range p.shaderItems {
		if !strings.EqualFold(p.shaderRows[i].packID, item.pack.ID) {
			return false
		}
	}
	return true
}

func (p *PreferencesDialog) buildShaderRow(item shaderDisplayItem) shaderRowWidget {
	row := adw.NewActionRow()
	row.SetUseMarkup(false)
	row.SetSubtitleLines(2)

	pill := gtk.NewLabel("Installed")
	pill.SetValign(gtk.AlignCenterValue)
	pill.AddCssClass("caption")
	pill.AddCssClass("status-pill")
	pill.AddCssClass("status-pill-applied")
	pill.SetVisible(false)
	row.AddSuffix(&pill.Widget)

	stack := gtk.NewStack()
	stack.SetValign(gtk.AlignCenterValue)
	stack.SetHhomogeneous(false)
	stack.SetVhomogeneous(false)

	btn := gtk.NewButton()
	btn.SetValign(gtk.AlignCenterValue)
	btn.ConnectClicked(&p.cbShaderRowClicked)
	stack.AddNamed(&btn.Widget, "button")

	spinner := adw.NewSpinner()
	spinner.SetSizeRequest(18, 18)
	spinner.SetValign(gtk.AlignCenterValue)
	spinner.SetHalign(gtk.AlignCenterValue)
	stack.AddNamed(&spinner.Widget, "spinner")

	row.AddSuffix(&stack.Widget)
	row.SetActivatableWidget(&btn.Widget)

	rw := shaderRowWidget{
		packID:        item.pack.ID,
		row:           row,
		installedPill: pill,
		stack:         stack,
		btn:           btn,
	}
	p.updateShaderRow(&rw, item)
	return rw
}

func (p *PreferencesDialog) updateShaderRow(rw *shaderRowWidget, item shaderDisplayItem) {
	title := item.pack.Name
	if item.pack.Required {
		title += " (Required)"
	}
	rw.row.SetTitle(title)
	rw.row.SetSubtitle(formatShaderPackSubtitle(item))

	isBusyThis := p.shaderBusy && (p.shaderBusyPackID == "" || strings.EqualFold(p.shaderBusyPackID, item.pack.ID))
	showSpinner := isBusyThis && (p.shaderBusyPackID != "" || item.installed != nil)
	if showSpinner {
		rw.stack.SetVisibleChildName("spinner")
	} else {
		rw.stack.SetVisibleChildName("button")
	}

	if item.installed != nil {
		if rw.installedPill != nil {
			rw.installedPill.SetVisible(true)
			tip := fmt.Sprintf("%d files installed", len(item.installed.Files))
			if len(item.installed.Files) == 1 {
				tip = "1 file installed"
			}
			rw.installedPill.SetTooltipText(tip)
		}
		rw.btn.SetLabel("Remove")
		rw.btn.AddCssClass("flat")
		rw.btn.AddCssClass("shader-remove-button")
		rw.btn.SetSensitive(!p.shaderBusy && p.actions.RemoveShaderPack != nil)
		rw.btn.SetTooltipText("Remove installed files for " + item.pack.Name)
		setAccessibleLabel(&rw.btn.Widget, "Remove "+item.pack.Name)
		p.shaderRowActions[rw.btn.GoPointer()] = shaderRowAction{remove: true, pack: item.pack}
	} else {
		if rw.installedPill != nil {
			rw.installedPill.SetVisible(false)
			rw.installedPill.SetTooltipText("")
		}
		rw.btn.SetLabel("Install")
		rw.btn.RemoveCssClass("flat")
		rw.btn.RemoveCssClass("shader-remove-button")
		rw.btn.SetSensitive(!p.shaderBusy && p.actions.InstallShaderPack != nil && item.pack.DownloadURL != "")
		rw.btn.SetTooltipText("Download and install " + item.pack.Name)
		setAccessibleLabel(&rw.btn.Widget, "Install "+item.pack.Name)
		p.shaderRowActions[rw.btn.GoPointer()] = shaderRowAction{remove: false, pack: item.pack}
	}
	p.shaderRowButtons[strings.ToLower(item.pack.ID)] = rw.btn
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
		if i < len(p.shaderRows) && p.shaderRows[i].row != nil {
			p.shaderRows[i].row.SetVisible(matches)
		}
		if matches {
			visible++
		}
	}

	if visible == 0 {
		if p.shadersEmpty != nil {
			if len(p.shaderItems) == 0 {
				p.shadersEmpty.SetTitle("No Shader Packs")
				p.shadersEmpty.SetDescription("Click Refresh to fetch shader packs from the ReShade shader catalog.")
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
