package ui

import (
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/planner"
)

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

	dlg := newConfirmDialog("Anti-Cheat Detected", body, "apply", "Apply", adw.ResponseDestructiveValue, nil)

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

func (m *detailModOps) hasPendingChanges() bool {
	if m.lastPlan.HasPendingChanges(m.currentStatus.Applied, m.currentStatus.Signature, m.currentStatus.Summary, m.providerVersions) {
		return true
	}
	return m.lastPlan.HasTargetDirChanged(m.currentStatus.Applied, m.currentStatus.TargetDir, m.targetDir)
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
		if m.lastPlan.HasTargetDirChanged(m.currentStatus.Applied, m.currentStatus.TargetDir, m.targetDir) {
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
