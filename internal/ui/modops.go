package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

type modOpResult struct {
	gen          uint64
	appID        string
	outcome      ApplyOutcome
	newAnalysis  *inspect.Analysis
	err          error
	wasRestore   bool
}

// detailModOps manages async Apply/Restore buttons, deployment status display, and anti-cheat confirmation.
type detailModOps struct {
	parentWindow *adw.ApplicationWindow
	appCtx       context.Context
	actions      Actions
	notifyToast  func(string)
	getState     func() (GameEntry, config.GameConfig, bool)
	onAnalysis   func(appID string, analysis inspect.Analysis)

	btnPlay      *gtk.Button
	btnApply     *gtk.Button
	btnRestore   *gtk.Button
	lblModStatus *gtk.Label

	busy          bool
	busyAppID     string
	busyLabel     string
	lastPlan      planner.Plan
	currentAppID  string
	currentStatus ModStatus

	opMu      sync.Mutex
	opGen     uint64
	pendingOp *modOpResult

	// Retained GTK/GLib callback closures and active dialog so Go GC cannot collect them.
	cbApplyClicked      func(gtk.Button)
	cbRestoreClicked    func(gtk.Button)
	cbAntiCheatResponse func(adw.AlertDialog, string)
	onOpFinished        glib.SourceFunc
	antiCheatDialog     *adw.AlertDialog
}

func newDetailModOps(
	builder *gtk.Builder,
	parentWindow *adw.ApplicationWindow,
	appCtx context.Context,
	actions Actions,
	notifyToast func(string),
	getState func() (GameEntry, config.GameConfig, bool),
	onAnalysis func(appID string, analysis inspect.Analysis),
) *detailModOps {
	m := &detailModOps{
		parentWindow: parentWindow,
		appCtx:       appCtx,
		actions:      actions,
		notifyToast:  notifyToast,
		getState:     getState,
		onAnalysis:   onAnalysis,
	}

	if obj := builder.GetObject("btn_play"); obj != nil {
		m.btnPlay = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_apply_mods"); obj != nil {
		m.btnApply = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("btn_restore_mods"); obj != nil {
		m.btnRestore = gtk.ButtonNewFromInternalPtr(obj.GoPointer())
	}
	if obj := builder.GetObject("lbl_mod_status"); obj != nil {
		m.lblModStatus = gtk.LabelNewFromInternalPtr(obj.GoPointer())
	}

	m.onOpFinished = func(_ uintptr) bool {
		m.handlePendingOp()
		return glib.SOURCE_REMOVE
	}

	m.wireButtons()
	return m
}

func (m *detailModOps) wireButtons() {
	if m.btnApply != nil {
		m.cbApplyClicked = func(_ gtk.Button) {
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
		m.btnApply.ConnectClicked(&m.cbApplyClicked)
	}

	if m.btnRestore != nil {
		m.cbRestoreClicked = func(_ gtk.Button) {
			if m.busy || m.actions.RestoreMods == nil || m.getState == nil {
				return
			}
			entry, _, ok := m.getState()
			if !ok {
				return
			}
			m.startRestore(entry)
		}
		m.btnRestore.ConnectClicked(&m.cbRestoreClicked)
	}
}

func (m *detailModOps) confirmAntiCheatApply(entry GameEntry, cfg config.GameConfig) {
	if m.parentWindow == nil {
		m.toast("Anti-cheat detected; confirm from CLI with --force")
		return
	}

	acNames := joinAntiCheatNames(entry.Analysis.AntiCheat)
	body := fmt.Sprintf(
		"%s uses %s. Deploying DLL injection mods may be blocked or risk an account ban. Proceed anyway?",
		entry.Game.Name,
		acNames,
	)

	dlg := adw.NewAlertDialog("Anti-Cheat Detected", body)
	dlg.AddResponse("cancel", "Cancel")
	dlg.AddResponse("apply", "Apply Anyway")
	dlg.SetResponseAppearance("apply", adw.ResponseDestructiveValue)
	dlg.SetDefaultResponse("cancel")
	dlg.SetCloseResponse("cancel")

	m.antiCheatDialog = dlg
	m.cbAntiCheatResponse = func(_ adw.AlertDialog, response string) {
		m.antiCheatDialog = nil
		if response == "apply" && !m.busy {
			m.startApply(entry, cfg, true)
		}
	}
	dlg.ConnectResponse(&m.cbAntiCheatResponse)
	dlg.Present(&m.parentWindow.Widget)
}

func (m *detailModOps) loadForGame(appID string) {
	m.currentAppID = appID
	m.currentStatus = ModStatus{Applied: false}

	if m.actions.ModStatus != nil && appID != "" {
		if status, err := m.actions.ModStatus(appID); err == nil {
			m.currentStatus = status
		}
	}
}

func (m *detailModOps) hasPlannedMods() bool {
	return m.lastPlan.PrimaryProxy.Filename != ""
}

func (m *detailModOps) hasPendingChanges() bool {
	planned := m.hasPlannedMods()
	if !m.currentStatus.Applied {
		return planned
	}
	if !planned {
		return true
	}
	appliedSig := m.currentStatus.Signature
	if appliedSig == "" {
		appliedSig = m.currentStatus.Summary
	}
	plannedSig := m.lastPlan.ApplySignature()
	if m.currentStatus.Signature == "" {
		plannedSig = m.lastPlan.DLLChainSummary()
	}
	return appliedSig != "" && plannedSig != "" && appliedSig != plannedSig
}

func (m *detailModOps) syncState(plan planner.Plan) {
	m.lastPlan = plan
	m.renderStatus()

	pending := m.hasPendingChanges()
	canApply := !m.busy && m.actions.ApplyMods != nil && pending
	if m.btnApply != nil {
		m.btnApply.SetSensitive(canApply)
		if canApply {
			m.btnApply.AddCssClass("suggested-action")
		} else {
			m.btnApply.RemoveCssClass("suggested-action")
		}
	}
	if m.btnPlay != nil {
		if canApply {
			m.btnPlay.RemoveCssClass("suggested-action")
		} else {
			m.btnPlay.AddCssClass("suggested-action")
		}
	}
	if m.btnRestore != nil {
		m.btnRestore.SetVisible(m.currentStatus.Applied)
		canRestore := !m.busy && m.actions.RestoreMods != nil && m.currentStatus.Applied
		m.btnRestore.SetSensitive(canRestore)
	}
}

func (m *detailModOps) renderStatus() {
	if m.lblModStatus == nil {
		return
	}
	m.lblModStatus.RemoveCssClass("status-pill-pending")
	m.lblModStatus.RemoveCssClass("status-pill-applied")

	if m.busy && m.busyAppID == m.currentAppID {
		label := m.busyLabel
		if label == "" {
			label = "Working…"
		}
		m.lblModStatus.SetText(label)
		m.lblModStatus.SetTooltipText("")
		m.lblModStatus.SetVisible(true)
		return
	}

	if m.hasPendingChanges() {
		m.lblModStatus.SetText("Pending")
		m.lblModStatus.AddCssClass("status-pill-pending")
		if m.currentStatus.Applied {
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
			m.lblModStatus.SetTooltipText("Deployed files: " + strings.Join(m.currentStatus.Files, ", "))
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
	m.busy = true
	m.busyAppID = entry.Game.AppID
	m.busyLabel = "Applying…"
	m.syncState(m.lastPlan)

	m.opMu.Lock()
	m.opGen++
	gen := m.opGen
	m.opMu.Unlock()

	ctx := m.baseCtx()

	go func() {
		outcome, err := m.actions.ApplyMods(ctx, entry, cfg, allowAntiCheat)
		if ctx.Err() != nil {
			return
		}
		var refreshed *inspect.Analysis
		if err == nil && m.actions.Reanalyze != nil && entry.Game.InstallDir != "" {
			if a, aErr := m.actions.Reanalyze(entry.Game.InstallDir); aErr == nil {
				refreshed = &a
			}
		}
		if ctx.Err() != nil {
			return
		}

		m.opMu.Lock()
		if gen != m.opGen {
			m.opMu.Unlock()
			return
		}
		m.pendingOp = &modOpResult{
			gen:         gen,
			appID:       entry.Game.AppID,
			outcome:     outcome,
			newAnalysis: refreshed,
			err:         err,
			wasRestore:  false,
		}
		m.opMu.Unlock()

		glib.IdleAdd(&m.onOpFinished, 0)
	}()
}

func (m *detailModOps) startRestore(entry GameEntry) {
	m.busy = true
	m.busyAppID = entry.Game.AppID
	m.busyLabel = "Restoring…"
	m.syncState(m.lastPlan)

	m.opMu.Lock()
	m.opGen++
	gen := m.opGen
	m.opMu.Unlock()

	ctx := m.baseCtx()

	go func() {
		outcome, err := m.actions.RestoreMods(ctx, entry)
		if ctx.Err() != nil {
			return
		}
		var refreshed *inspect.Analysis
		if err == nil && m.actions.Reanalyze != nil && entry.Game.InstallDir != "" {
			if a, aErr := m.actions.Reanalyze(entry.Game.InstallDir); aErr == nil {
				refreshed = &a
			}
		}
		if ctx.Err() != nil {
			return
		}

		m.opMu.Lock()
		if gen != m.opGen {
			m.opMu.Unlock()
			return
		}
		m.pendingOp = &modOpResult{
			gen:         gen,
			appID:       entry.Game.AppID,
			outcome:     outcome,
			newAnalysis: refreshed,
			err:         err,
			wasRestore:  true,
		}
		m.opMu.Unlock()

		glib.IdleAdd(&m.onOpFinished, 0)
	}()
}

func (m *detailModOps) handlePendingOp() {
	m.opMu.Lock()
	res := m.pendingOp
	m.pendingOp = nil
	curGen := m.opGen
	m.opMu.Unlock()

	if res == nil || res.gen != curGen {
		return
	}

	m.busy = false
	m.busyAppID = ""
	m.busyLabel = ""

	if res.err != nil {
		if res.wasRestore {
			m.toast("Restore failed: " + res.err.Error())
		} else {
			m.toast("Apply failed: " + res.err.Error())
		}
		m.syncState(m.lastPlan)
		return
	}

	if res.appID == m.currentAppID {
		m.currentStatus = res.outcome.Status
	}
	if res.newAnalysis != nil && m.onAnalysis != nil {
		m.onAnalysis(res.appID, *res.newAnalysis)
	}
	m.syncState(m.lastPlan)

	if res.outcome.Message != "" {
		m.toast(res.outcome.Message)
	}
}

func (m *detailModOps) toast(msg string) {
	if m.notifyToast != nil && msg != "" {
		m.notifyToast(msg)
	}
}
