package ui

import (
	"context"
	"fmt"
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
	parentWindow      *adw.ApplicationWindow
	appCtx            context.Context
	actions           Actions
	notifyToast       func(string)
	showError         errorDialogPresenter
	getState          func() (GameEntry, config.GameConfig, bool)
	onAnalysis        func(appID string, analysis inspect.Analysis)
	onBusyChanged     func(busy bool)
	onRestored        func(appID string, updatedCfg *config.GameConfig)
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
	onRestored func(appID string, updatedCfg *config.GameConfig),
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
	m.lblModStatus = getWidget(builder, "lbl_mod_status", gtk.LabelNewFromInternalPtr)
	m.btnDriftDetails = getWidget(builder, "btn_drift_details", gtk.MenuButtonNewFromInternalPtr)
	m.btnCopyDrift = getButton(builder, "btn_copy_mod_drift")
	m.lblDriftDetails = getWidget(builder, "lbl_mod_drift_details", gtk.LabelNewFromInternalPtr)
	m.lblDriftHint = getWidget(builder, "lbl_mod_drift_hint", gtk.LabelNewFromInternalPtr)
	m.spinnerStatus = getWidget(builder, "spinner_mod_status", adw.SpinnerNewFromInternalPtr)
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
		m.onRestored(res.appID, res.outcome.UpdatedConfig)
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
