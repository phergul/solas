package ui

import (
	"fmt"
	"log/slog"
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

type shaderRowWidget struct {
	packID  string
	row     *adw.ActionRow
	stack   *gtk.Stack
	btn     *gtk.Button
	spinner *adw.Spinner
}

func (p *PreferencesDialog) initShadersTab(builder *gtk.Builder) {
	p.rowShadersLocation = getActionRow(builder, "row_shaders_location")
	p.btnOpenShadersDir = getButton(builder, "btn_open_shaders_dir")
	p.btnUpdateShaders = getButton(builder, "btn_update_shaders")
	p.btnRefreshShaders = getButton(builder, "btn_refresh_shaders")
	if obj := builder.GetObject("refresh_shaders_stack"); obj != nil {
		p.refreshShadersStack = gtk.StackNewFromInternalPtr(obj.GoPointer())
	}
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
		if installed, err := p.actions.ListInstalledShaders(); err != nil {
			slog.Warn("failed to list installed shader packs", "err", err)
		} else {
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
		packID:  item.pack.ID,
		row:     row,
		stack:   stack,
		btn:     btn,
		spinner: spinner,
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
		rw.btn.SetLabel("Remove")
		rw.btn.SetSensitive(!p.shaderBusy && p.actions.RemoveShaderPack != nil)
		rw.btn.SetTooltipText("Remove installed files for " + item.pack.Name)
		setAccessibleLabel(&rw.btn.Widget, "Remove "+item.pack.Name)
		p.shaderRowActions[rw.btn.GoPointer()] = shaderRowAction{remove: true, pack: item.pack}
	} else {
		rw.btn.SetLabel("Install")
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
