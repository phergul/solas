package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type modOpResult struct {
	appID      string
	gameName   string
	outcome    ApplyOutcome
	err        error
	wasRestore bool
}

type modStatusResult struct {
	appID  string
	status ModStatus
	err    error
}

// detailModOps manages async Apply/Restore buttons, deployment status display, and anti-cheat confirmation.
type detailModOps struct {
	parentWindow   *adw.ApplicationWindow
	appCtx         context.Context
	actions        Actions
	notifyToast    func(string)
	showError      errorDialogPresenter
	getState       func() (GameEntry, config.GameConfig, bool)
	onAnalysis     func(appID string, analysis inspect.Analysis)
	onBusyChanged     func(busy bool)
	onRestored        func(appID string)
	onModStateChanged func(appID string, applied, drifted bool, summary string)

	btnApply        *gtk.Button
	btnRestore      *gtk.Button
	lblModStatus    *gtk.Label
	btnDriftDetails *gtk.MenuButton
	btnCopyDrift    *gtk.Button
	lblDriftDetails *gtk.Label
	lblDriftHint    *gtk.Label
	spinnerStatus   *adw.Spinner
	progress        *progressView

	busy             bool
	busyAppID        string
	busyGameName     string
	busyLabel        string
	lastPlan         planner.Plan
	targetDir        string
	currentAppID     string
	currentStatus    ModStatus
	statusCache      map[string]ModStatus
	statusLoading    bool
	syncSeq          uint64
	providerVersions map[string]string

	statusSlot   asyncSlot[modStatusResult]
	opSlot       asyncSlot[modOpResult]
	progressSlot asyncSlot[fetch.Progress]

	// Retained GTK/GLib callback closures and active dialog so Go GC cannot collect them.
	cbApplyClicked      func(gtk.Button)
	cbRestoreClicked    func(gtk.Button)
	cbCopyDriftClicked  func(gtk.Button)
	cbAntiCheatResponse func(adw.AlertDialog, string)
	antiCheatDialog     *adw.AlertDialog
	pendingACEntry      GameEntry
	pendingACCfg        config.GameConfig
}

func newDetailModOps(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	actions Actions,
	notifyToast func(string),
	showError errorDialogPresenter,
	getState func() (GameEntry, config.GameConfig, bool),
	onAnalysis func(appID string, analysis inspect.Analysis),
	onBusyChanged func(busy bool),
	onRestored func(appID string),
	onModStateChanged func(appID string, applied, drifted bool, summary string),
) *detailModOps {
	m := &detailModOps{
		parentWindow:      parentWindow,
		appCtx:            appCtx,
		actions:           actions,
		notifyToast:       notifyToast,
		showError:         showError,
		getState:          getState,
		onAnalysis:        onAnalysis,
		onBusyChanged:     onBusyChanged,
		onRestored:        onRestored,
		onModStateChanged: onModStateChanged,
		statusCache:       make(map[string]ModStatus),
	}

	m.btnApply = getButton(builder, "btn_apply_mods")
	m.btnRestore = getButton(builder, "btn_restore_mods")
	if obj := builder.GetObject("lbl_mod_status"); obj != nil {
		m.lblModStatus = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_drift_details"); obj != nil {
		m.btnDriftDetails = gtk.MenuButtonNewFromInternalPtr(obj.GoPointer())
	}
	m.btnCopyDrift = getButton(builder, "btn_copy_mod_drift")
	if obj := builder.GetObject("lbl_mod_drift_details"); obj != nil {
		m.lblDriftDetails = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("lbl_mod_drift_hint"); obj != nil {
		m.lblDriftHint = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("spinner_mod_status"); obj != nil {
		m.spinnerStatus = adw.SpinnerNewFromInternalPtr(obj.GoPointer())
	}
	m.progress = newProgressView(builder, "mod_progress_revealer", "mod_progress_bar", "mod_progress_label")

	m.statusSlot.init(m.handlePendingStatus)
	m.opSlot.init(m.handlePendingOp)
	m.progressSlot.init(func(p fetch.Progress) {
		if m.busy && m.progress != nil {
			m.progress.Show(p)
		}
	})
	m.cbAntiCheatResponse = func(_ adw.AlertDialog, response string) {
		entry := m.pendingACEntry
		cfg := m.pendingACCfg
		m.antiCheatDialog = nil
		m.pendingACEntry = GameEntry{}
		m.pendingACCfg = config.GameConfig{}
		if response == "apply" && !m.busy {
			m.startApply(entry, cfg, true)
		}
	}

	m.wireButtons()
	return m
}

func (m *detailModOps) wireButtons() {
	if m.btnCopyDrift != nil {
		m.cbCopyDriftClicked = func(_ gtk.Button) {
			if m.lblDriftDetails == nil {
				return
			}
			text := strings.TrimSpace(m.lblDriftDetails.GetText())
			if text == "" {
				return
			}
			m.popdownDrift()
			if copyToClipboard(text) {
				m.toast("Copied drift details")
			}
		}
		m.btnCopyDrift.ConnectClicked(&m.cbCopyDriftClicked)
	}

	if m.btnApply != nil {
		m.cbApplyClicked = func(_ gtk.Button) {
			m.triggerApply()
		}
		m.btnApply.ConnectClicked(&m.cbApplyClicked)
	}

	if m.btnRestore != nil {
		m.cbRestoreClicked = func(_ gtk.Button) {
			m.triggerRestore()
		}
		m.btnRestore.ConnectClicked(&m.cbRestoreClicked)
	}
}

func (m *detailModOps) triggerApply() {
	if m.busy || m.actions.ApplyMods == nil || m.getState == nil {
		return
	}
	entry, cfg, ok := m.getState()
	if !ok {
		return
	}
	if entry.Analysis.HasAntiCheat() && cfg.Mods.AnyEnabled() {
		m.confirmAntiCheatApply(entry, cfg)
		return
	}
	m.startApply(entry, cfg, false)
}

func (m *detailModOps) triggerRestore() {
	if m.busy || m.actions.RestoreMods == nil || m.getState == nil {
		return
	}
	entry, _, ok := m.getState()
	if !ok {
		return
	}
	m.startRestore(entry)
}

func (m *detailModOps) confirmAntiCheatApply(entry GameEntry, cfg config.GameConfig) {
	if m.antiCheatDialog != nil {
		return
	}
	if m.parentWindow == nil {
		m.toast("Anti-cheat detected; confirm from CLI with --force")
		return
	}

	acNames := joinStringTypes(entry.Analysis.AntiCheat, "None detected")
	body := fmt.Sprintf(
		"%s uses %s. Applying DLL injection mods may be blocked or risk an account ban. Proceed anyway?",
		entry.Game.Name,
		acNames,
	)

	dlg := adw.NewAlertDialog("Anti-Cheat Detected", body)
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("apply", "Apply")
	dlg.SetResponseAppearance("apply", adw.ResponseDestructiveValue)
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	m.antiCheatDialog = dlg
	m.pendingACEntry = entry
	m.pendingACCfg = cfg
	dlg.ConnectResponse(&m.cbAntiCheatResponse)
	dlg.Present(&m.parentWindow.Widget)
}

func (m *detailModOps) loadForGame(entry GameEntry) {
	m.popdownDrift()
	m.statusSlot.invalidate()
	m.statusLoading = false

	appID := entry.Game.AppID
	m.currentAppID = appID
	if cached, ok := m.statusCache[appID]; ok {
		m.currentStatus = cached
	} else {
		m.currentStatus = ModStatus{
			Applied:      entry.Applied,
			Drifted:      entry.Applied && entry.Drifted,
			DriftSummary: entry.DriftSummary,
		}
	}

	if m.actions.ModStatus == nil || appID == "" {
		return
	}
	m.statusLoading = true
	gen := m.statusSlot.nextGen()
	ctx := m.baseCtx()
	go func() {
		status, err := m.actions.ModStatus(appID)
		if ctx.Err() != nil {
			return
		}
		m.statusSlot.deliver(gen, modStatusResult{
			appID:  appID,
			status: status,
			err:    err,
		})
	}()
}

func (m *detailModOps) handlePendingStatus(res modStatusResult) {
	if res.appID != m.currentAppID {
		return
	}
	m.statusLoading = false
	if res.err != nil {
		m.toast("Failed to read mod status: " + res.err.Error())
		return
	}
	if m.busy && m.busyAppID == res.appID {
		return
	}
	if m.statusCache == nil {
		m.statusCache = make(map[string]ModStatus)
	}
	m.statusCache[res.appID] = res.status

	prevStatus := m.currentStatus
	m.currentStatus = res.status

	prevApplied := prevStatus.Applied
	prevDrifted := prevStatus.Applied && prevStatus.Drifted
	nextDrifted := res.status.Applied && res.status.Drifted
	if m.onModStateChanged != nil && (prevApplied != res.status.Applied || prevDrifted != nextDrifted || prevStatus.DriftSummary != res.status.DriftSummary) {
		m.onModStateChanged(res.appID, res.status.Applied, nextDrifted, res.status.DriftSummary)
	}
	if !modStatusEqual(prevStatus, res.status) {
		m.syncStateAndNotify()
	}
}

func (m *detailModOps) cancelStatusLoad() {
	m.statusSlot.invalidate()
	m.statusLoading = false
}

func (m *detailModOps) clearStatusCache() {
	clear(m.statusCache)
}

func modStatusEqual(a, b ModStatus) bool {
	return a.Applied == b.Applied &&
		a.TargetDir == b.TargetDir &&
		a.Summary == b.Summary &&
		a.Signature == b.Signature &&
		a.Drifted == b.Drifted &&
		a.DriftSummary == b.DriftSummary &&
		a.TargetDirMissing == b.TargetDirMissing &&
		slices.Equal(a.Files, b.Files)
}

func (m *detailModOps) popdownDrift() {
	if m.btnDriftDetails != nil {
		m.btnDriftDetails.Popdown()
	}
}

func (m *detailModOps) setProviderVersions(versions map[string]string) {
	m.providerVersions = versions
}

func (m *detailModOps) targetDirMoved() bool {
	if !m.currentStatus.Applied || !m.lastPlan.HasFileMods() {
		return false
	}
	appliedDir := strings.TrimSpace(m.currentStatus.TargetDir)
	plannedDir := strings.TrimSpace(m.targetDir)
	if appliedDir == "" || plannedDir == "" {
		return false
	}
	return filepath.Clean(appliedDir) != filepath.Clean(plannedDir)
}

func (m *detailModOps) hasPendingChanges() bool {
	if m.lastPlan.HasPendingChanges(m.currentStatus.Applied, m.currentStatus.Signature, m.currentStatus.Summary, m.providerVersions) {
		return true
	}
	return m.targetDirMoved()
}

func (m *detailModOps) hasDrift() bool {
	return m.currentStatus.Applied && m.currentStatus.Drifted
}

func (m *detailModOps) canReapplyDrift() bool {
	return m.hasDrift() && !m.currentStatus.TargetDirMissing && m.lastPlan.HasFileMods()
}

func (m *detailModOps) syncState(plan planner.Plan, targetDir string) {
	m.syncSeq++
	m.lastPlan = plan
	m.targetDir = targetDir
	m.renderStatus()
	m.renderDriftDetails()

	pending := m.hasPendingChanges()
	reapplyDrift := m.canReapplyDrift()
	canApply := !m.busy && m.actions.ApplyMods != nil && (pending || reapplyDrift)
	busyOther := m.busy && m.busyAppID != m.currentAppID
	busyTip := ""
	if busyOther {
		busyTip = fmt.Sprintf("Waiting for %s (%s) to finish", strings.TrimSuffix(m.busyLabel, "…"), m.busyGameName)
	}

	if m.btnApply != nil {
		if reapplyDrift && !pending {
			m.btnApply.SetLabel("Re-_apply")
		} else {
			m.btnApply.SetLabel("_Apply")
		}
		m.btnApply.SetSensitive(canApply)
		if canApply {
			m.btnApply.AddCssClass("suggested-action")
		} else {
			m.btnApply.RemoveCssClass("suggested-action")
		}
		switch {
		case busyOther:
			m.btnApply.SetTooltipText(busyTip)
		case reapplyDrift && !pending:
			tip := "Re-apply missing or modified mod files"
			if m.currentStatus.DriftSummary != "" {
				tip = fmt.Sprintf("Re-apply drifted mod files (%s)", m.currentStatus.DriftSummary)
			}
			m.btnApply.SetTooltipText(tip)
		default:
			m.btnApply.SetTooltipText("Download, verify, and apply planned mod files with automatic backups")
		}
	}
	if m.btnRestore != nil {
		m.btnRestore.SetVisible(m.currentStatus.Applied)
		canRestore := !m.busy && m.actions.RestoreMods != nil && m.currentStatus.Applied
		m.btnRestore.SetSensitive(canRestore)
		if busyOther {
			m.btnRestore.SetTooltipText(busyTip)
		} else {
			m.btnRestore.SetTooltipText("Remove applied mods and restore original game files from backup")
		}
	}
}

func (m *detailModOps) syncStateAndNotify() {
	m.syncState(m.lastPlan, m.targetDir)
	if m.onBusyChanged != nil {
		m.onBusyChanged(m.busy)
	}
}

func (m *detailModOps) canApplyNow() bool {
	return !m.busy && m.actions.ApplyMods != nil && (m.hasPendingChanges() || m.canReapplyDrift())
}

func (m *detailModOps) renderDriftDetails() {
	if m.btnDriftDetails == nil {
		return
	}
	if !m.hasDrift() || m.busy {
		m.btnDriftDetails.Popdown()
		m.btnDriftDetails.SetVisible(false)
		return
	}

	details := strings.ReplaceAll(m.currentStatus.DriftSummary, "; ", "\n")
	if details == "" {
		details = "Applied mod files no longer match the backup manifest."
	}
	if m.lblDriftDetails != nil {
		m.lblDriftDetails.SetText(details)
	}
	if m.lblDriftHint != nil {
		if m.currentStatus.TargetDirMissing {
			m.lblDriftHint.SetText("The mod target directory no longer exists. Click Restore to clear the stale backup manifest.")
		} else {
			m.lblDriftHint.SetText("Re-apply restores mod files and updates backups, or Restore reverts to original game files.")
		}
	}
	if m.currentStatus.DriftSummary != "" {
		m.btnDriftDetails.SetTooltipText("Drifted files: " + m.currentStatus.DriftSummary)
	} else {
		m.btnDriftDetails.SetTooltipText("Inspect drifted mod files")
	}
	m.btnDriftDetails.SetVisible(true)
}

func (m *detailModOps) renderStatus() {
	if m.lblModStatus == nil {
		return
	}
	m.lblModStatus.RemoveCssClass("status-pill-pending")
	m.lblModStatus.RemoveCssClass("status-pill-applied")
	m.lblModStatus.RemoveCssClass("status-pill-drifted")

	if m.spinnerStatus != nil {
		m.spinnerStatus.SetVisible(m.busy)
	}
	if m.busy {
		if m.busyAppID == m.currentAppID {
			label := m.busyLabel
			if label == "" {
				label = "Working…"
			}
			m.lblModStatus.SetText(label)
			m.lblModStatus.SetTooltipText("")
		} else {
			m.lblModStatus.SetText("Busy")
			m.lblModStatus.SetTooltipText(fmt.Sprintf("%s %s in progress", strings.TrimSuffix(m.busyLabel, "…"), m.busyGameName))
		}
		m.lblModStatus.SetVisible(true)
		return
	}

	if m.hasDrift() {
		if m.btnDriftDetails != nil {
			m.lblModStatus.SetVisible(false)
			return
		}
		m.lblModStatus.SetText("Drifted")
		m.lblModStatus.AddCssClass("status-pill-drifted")
		if m.currentStatus.DriftSummary != "" {
			m.lblModStatus.SetTooltipText("Applied mod files changed on disk: " + m.currentStatus.DriftSummary)
		} else {
			m.lblModStatus.SetTooltipText("Applied mod files no longer match the backup manifest")
		}
		m.lblModStatus.SetVisible(true)
		return
	}

	if m.hasPendingChanges() {
		m.lblModStatus.SetText("Pending")
		m.lblModStatus.AddCssClass("status-pill-pending")
		if m.targetDirMoved() {
			m.lblModStatus.SetTooltipText("Selected target executable is in a different directory than currently applied mods")
		} else if m.currentStatus.Applied {
			m.lblModStatus.SetTooltipText("Selected mods differ from currently applied files")
		} else {
			m.lblModStatus.SetTooltipText("Selected mods have not been applied yet")
		}
		m.lblModStatus.SetVisible(true)
		return
	}

	if m.currentStatus.Applied {
		m.lblModStatus.SetText("Applied")
		m.lblModStatus.AddCssClass("status-pill-applied")
		if len(m.currentStatus.Files) > 0 {
			m.lblModStatus.SetTooltipText("Applied files: " + strings.Join(m.currentStatus.Files, ", "))
		} else {
			m.lblModStatus.SetTooltipText("Mods applied")
		}
		m.lblModStatus.SetVisible(true)
		return
	}

	m.lblModStatus.SetVisible(false)
}

func (m *detailModOps) baseCtx() context.Context {
	if m.appCtx != nil {
		return m.appCtx
	}
	return context.Background()
}

func (m *detailModOps) startApply(entry GameEntry, cfg config.GameConfig, allowAntiCheat bool) {
	m.runOp(entry.Game.AppID, entry.Game.Name, "Applying…", false, func(ctx context.Context) (ApplyOutcome, error) {
		return m.actions.ApplyMods(ctx, entry, cfg, allowAntiCheat)
	})
}

func (m *detailModOps) startRestore(entry GameEntry) {
	m.runOp(entry.Game.AppID, entry.Game.Name, "Restoring…", true, func(ctx context.Context) (ApplyOutcome, error) {
		return m.actions.RestoreMods(ctx, entry)
	})
}

func (m *detailModOps) runOp(appID, gameName, label string, wasRestore bool, fn func(context.Context) (ApplyOutcome, error)) {
	m.statusSlot.invalidate()
	m.statusLoading = false
	m.busy = true
	m.busyAppID = appID
	m.busyGameName = gameName
	m.busyLabel = label
	m.syncStateAndNotify()

	gen := m.opSlot.nextGen()
	progGen := m.progressSlot.nextGen()
	if m.progress != nil {
		m.progress.Show(fetch.Progress{
			Stage:         strings.TrimSuffix(label, "…"),
			Indeterminate: true,
		})
	}
	ctx := fetch.WithProgress(m.baseCtx(), func(p fetch.Progress) {
		m.progressSlot.deliver(progGen, p)
	})

	go func() {
		outcome, err := fn(ctx)
		if ctx.Err() != nil {
			return
		}

		m.opSlot.deliver(gen, modOpResult{
			appID:      appID,
			gameName:   gameName,
			outcome:    outcome,
			err:        err,
			wasRestore: wasRestore,
		})
	}()
}

func (m *detailModOps) cleanup() {
	m.statusSlot.invalidate()
	m.statusLoading = false
	m.opSlot.invalidate()
	m.progressSlot.invalidate()
	if m.progress != nil {
		m.progress.Hide()
	}
}

func (m *detailModOps) handlePendingOp(res modOpResult) {
	m.busy = false
	m.busyAppID = ""
	m.busyGameName = ""
	m.busyLabel = ""
	m.progressSlot.invalidate()
	if m.progress != nil {
		m.progress.Hide()
	}

	if res.err != nil {
		if m.showError != nil {
			heading := "Apply Failed"
			summary := "Could not apply mods."
			if res.gameName != "" {
				summary = fmt.Sprintf("Could not apply mods for %s.", res.gameName)
			}
			if res.wasRestore {
				heading = "Restore Failed"
				summary = "Could not restore original game files."
				if res.gameName != "" {
					summary = fmt.Sprintf("Could not restore original files for %s.", res.gameName)
				}
			}
			m.showError(heading, summary, res.err.Error())
		} else if res.wasRestore {
			m.toast("Restore failed: " + res.err.Error())
		} else {
			m.toast("Apply failed: " + res.err.Error())
		}
		m.syncStateAndNotify()
		return
	}

	if m.statusCache == nil {
		m.statusCache = make(map[string]ModStatus)
	}
	m.statusCache[res.appID] = res.outcome.Status
	if res.appID == m.currentAppID {
		m.currentStatus = res.outcome.Status
	}
	if m.onModStateChanged != nil {
		m.onModStateChanged(res.appID, res.outcome.Status.Applied, res.outcome.Status.Applied && res.outcome.Status.Drifted, res.outcome.Status.DriftSummary)
	}

	beforeSync := m.syncSeq
	if res.outcome.RefreshedAnalysis != nil && m.onAnalysis != nil {
		m.onAnalysis(res.appID, *res.outcome.RefreshedAnalysis)
	}
	if res.wasRestore && m.onRestored != nil {
		m.onRestored(res.appID)
	}
	if m.syncSeq == beforeSync {
		m.syncStateAndNotify()
	}

	if res.outcome.Message != "" {
		m.toast(res.outcome.Message)
	}
}

func (m *detailModOps) toast(msg string) {
	if m.notifyToast != nil && msg != "" {
		m.notifyToast(msg)
	}
}
