package ui

import (
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/tweaks"
)

const (
	reshadeIndexOff      uint32 = 0
	reshadeIndexStandard uint32 = 1
	reshadeIndexAddon    uint32 = 2
)

// detailControls binds Preset, Tweak, and Mod preference widgets and retains their signal closures.
type detailControls struct {
	hostInfo      host.Info
	onChanged     func()
	onOpenShaders func()
	populating    bool

	// User-explicit mod values preserved while forced by another mod.
	userReShadeMode      config.ReShadeMode
	userAltProxyFallback bool
	altProxyForced       bool
	catalogIdx           catalog.Index
	installedShaders     []fetch.InstalledShaderPack
	currentAppID         string
	currentAnalysis      inspect.Analysis
	currentArch          inspect.Arch
	currentRenoDX        *catalog.RenoDXMatch
	userRenoDXOverride   string
	renodxOptions        []catalog.RenoDXOption
	renodxOptionsCache   map[inspect.Arch][]catalog.RenoDXOption
	currentLuma          *catalog.LumaMatch
	userLumaOverride     string

	picker *renoDXPickerDialog
	tweaks *tweakBindings

	rowExtraEnv      *adw.EntryRow
	rowExtraArgs     *adw.EntryRow
	appliedExtraEnv  string
	appliedExtraArgs string

	rowModReShade         *adw.ComboRow
	rowModReShadeShaders  *adw.ActionRow
	rowModRenoDX          *adw.ActionRow
	swModRenoDX           *gtk.Switch
	btnRenoDXBrowse       *gtk.Button
	btnRenoDXAddonReset   *gtk.Button
	rowModLuma            *adw.SwitchRow
	rowModOptiScaler      *adw.ExpanderRow
	rowModAltProxy        *adw.SwitchRow
	rowModOptiScalerNVAPI *adw.SwitchRow
	rowModSpecialK        *adw.SwitchRow
	rowModTargetExe       *adw.ExpanderRow
	btnTargetExeReset     *gtk.Button
	userTargetExeOverride string
	targetExeChildRows    []*adw.ActionRow
	targetExeRadios       []*gtk.CheckButton
	targetExeByPtr        map[uintptr]string

	// Retained GTK/GObject callback closures so Go GC cannot collect active handlers.
	notifyCallbacks     []*func(gobject.Object, uintptr)
	entryCallbacks      []*func(adw.EntryRow)
	focusControllers    []*gtk.EventControllerFocus
	focusLeaveCallbacks []*func(gtk.EventControllerFocus)
	cbTargetExeToggled  func(gtk.CheckButton)
	cbOpenShaders       func(adw.ActionRow)
	cbRenoDXBrowse      func(gtk.Button)
	cbRenoDXResetPick   func(gtk.Button)
	cbTargetExeReset    func(gtk.Button)
}

func newDetailControls(builder *gtk.Builder, parentWindow *adw.ApplicationWindow, hostInfo host.Info, onChanged func(), onOpenShaders func()) *detailControls {
	c := &detailControls{
		hostInfo:       hostInfo,
		onChanged:      onChanged,
		onOpenShaders:  onOpenShaders,
		picker:         newRenoDXPickerDialog(builder, parentWindow),
		targetExeByPtr: make(map[uintptr]string),
	}

	c.tweaks = newTweakBindings(c, builder, tweaks.Default())

	c.rowExtraEnv = getEntryRow(builder, "row_extra_env")
	c.rowExtraArgs = getEntryRow(builder, "row_extra_args")

	c.rowModReShade = getComboRow(builder, "row_mod_reshade")
	c.rowModReShadeShaders = getActionRow(builder, "row_mod_reshade_shaders")
	c.rowModRenoDX = getActionRow(builder, "row_mod_renodx")
	c.swModRenoDX = getWidget(builder, "sw_mod_renodx", gtk.SwitchNewFromInternalPtr)
	c.btnRenoDXBrowse = getButton(builder, "btn_renodx_browse")
	c.btnRenoDXAddonReset = getButton(builder, "btn_renodx_addon_reset")
	c.rowModLuma = getSwitchRow(builder, "row_mod_luma")
	c.rowModOptiScaler = getExpanderRow(builder, "row_mod_optiscaler")
	c.rowModAltProxy = getSwitchRow(builder, "row_mod_alt_proxy")
	c.rowModOptiScalerNVAPI = getSwitchRow(builder, "row_mod_optiscaler_nvapi")
	c.rowModSpecialK = getSwitchRow(builder, "row_mod_specialk")
	c.rowModTargetExe = getExpanderRow(builder, "row_mod_target_exe")
	c.btnTargetExeReset = getButton(builder, "btn_target_exe_reset")

	c.wireSignals()
	c.syncDependentSensitivity()

	return c
}

func (c *detailControls) wireSignals() {
	if c.rowModReShade != nil {
		c.connectProp(&c.rowModReShade.Object, "selected", func() {
			if !c.isRenoDXActive() && !c.isLumaActive() {
				c.userReShadeMode = c.selectedReShadeMode()
			}
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}
	if c.rowModReShadeShaders != nil {
		c.cbOpenShaders = func(_ adw.ActionRow) {
			if c.onOpenShaders != nil {
				c.onOpenShaders()
			}
		}
		c.rowModReShadeShaders.ConnectActivated(&c.cbOpenShaders)
	}

	if c.rowModAltProxy != nil {
		c.connectProp(&c.rowModAltProxy.Object, "active", func() {
			if !c.altProxyForced {
				c.userAltProxyFallback = c.rowModAltProxy.GetActive()
			}
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	for _, sw := range []*adw.SwitchRow{
		c.rowModLuma,
		c.rowModOptiScalerNVAPI,
		c.rowModSpecialK,
	} {
		if sw == nil {
			continue
		}
		c.connectProp(&sw.Object, "active", func() {
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	if c.rowModOptiScaler != nil {
		c.connectProp(&c.rowModOptiScaler.Object, "enable-expansion", func() {
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	c.cbTargetExeToggled = func(btn gtk.CheckButton) {
		if c.populating || !btn.GetActive() {
			return
		}
		val, ok := c.targetExeByPtr[btn.GoPointer()]
		if !ok {
			return
		}
		c.userTargetExeOverride = val
		c.syncTargetExeSubtitle(val)
		c.emitChanged()
	}

	if c.btnTargetExeReset != nil {
		c.cbTargetExeReset = func(_ gtk.Button) {
			if len(c.targetExeRadios) > 0 {
				c.targetExeRadios[0].SetActive(true)
				return
			}
			if c.userTargetExeOverride != "" {
				c.userTargetExeOverride = ""
				c.syncTargetExeSubtitle("")
				c.emitChanged()
			}
		}
		c.btnTargetExeReset.ConnectClicked(&c.cbTargetExeReset)
	}

	openRenoDXPicker := func() {
		if c.picker == nil {
			return
		}
		expectedAppID := c.currentAppID
		c.picker.Present(c.renodxOptions, c.currentRenoDX, c.userRenoDXOverride, func(chosen string) {
			if expectedAppID == "" || c.currentAppID != expectedAppID {
				return
			}
			c.userRenoDXOverride = strings.TrimSpace(chosen)
			c.updateRenoDXActions()
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}
	if c.swModRenoDX != nil {
		c.connectProp(&c.swModRenoDX.Object, "active", func() {
			c.syncDependentSensitivity()
			c.emitChanged()
			if c.swModRenoDX.GetActive() && c.currentRenoDX == nil && c.userRenoDXOverride == "" && len(c.renodxOptions) > 0 {
				openRenoDXPicker()
			}
		})
	}
	if c.btnRenoDXBrowse != nil {
		c.cbRenoDXBrowse = func(_ gtk.Button) {
			openRenoDXPicker()
		}
		c.btnRenoDXBrowse.ConnectClicked(&c.cbRenoDXBrowse)
	}
	if c.btnRenoDXAddonReset != nil {
		c.cbRenoDXResetPick = func(_ gtk.Button) {
			c.userRenoDXOverride = ""
			c.updateRenoDXActions()
			c.syncDependentSensitivity()
			c.emitChanged()
		}
		c.btnRenoDXAddonReset.ConnectClicked(&c.cbRenoDXResetPick)
	}

	c.wireEntryRow(c.rowExtraEnv, &c.appliedExtraEnv, func(_ string) { c.emitChanged() })
	c.wireEntryRow(c.rowExtraArgs, &c.appliedExtraArgs, func(_ string) { c.emitChanged() })
}

func (c *detailControls) wireEntryRow(er *adw.EntryRow, target *string, onApplied func(string)) {
	if er == nil {
		return
	}
	cb := func(_ adw.EntryRow) {
		val := er.GetText()
		*target = val
		if onApplied != nil {
			onApplied(val)
		}
	}
	c.entryCallbacks = append(c.entryCallbacks, &cb)
	er.ConnectApply(&cb)

	fc := gtk.NewEventControllerFocus()
	leaveCb := func(_ gtk.EventControllerFocus) {
		if c.populating {
			return
		}
		cur := er.GetText()
		if cur != *target {
			*target = cur
			// Re-setting text clears AdwEntryRow's unapplied state indicator.
			prevPop := c.populating
			c.populating = true
			er.SetText(cur)
			c.populating = prevPop
			if onApplied != nil {
				onApplied(cur)
			}
		}
	}
	c.focusControllers = append(c.focusControllers, fc)
	c.focusLeaveCallbacks = append(c.focusLeaveCallbacks, &leaveCb)
	fc.ConnectLeave(&leaveCb)
	er.AddController(&fc.EventController)
}

func (c *detailControls) commitPendingEntries() {
	if c.populating {
		return
	}
	changed := false
	commit := func(er *adw.EntryRow, target *string) {
		if er == nil {
			return
		}
		cur := er.GetText()
		if cur != *target {
			*target = cur
			prevPop := c.populating
			c.populating = true
			er.SetText(cur)
			c.populating = prevPop
			changed = true
		}
	}
	commit(c.rowExtraEnv, &c.appliedExtraEnv)
	commit(c.rowExtraArgs, &c.appliedExtraArgs)
	if c.tweaks != nil && c.tweaks.commitPendingEntries() {
		changed = true
	}
	if changed {
		c.emitChanged()
	}
}

func (c *detailControls) connectProp(obj *gobject.Object, propName string, handler func()) {
	c.notifyCallbacks = append(c.notifyCallbacks, connectPropNotify(obj, propName, &c.populating, handler))
}

func (c *detailControls) emitChanged() {
	if c.populating || c.onChanged == nil {
		return
	}
	c.onChanged()
}

func (c *detailControls) setCatalog(idx catalog.Index) {
	c.catalogIdx = idx
	clear(c.renodxOptionsCache)
}

func (c *detailControls) cachedRenoDXOptions(arch inspect.Arch) []catalog.RenoDXOption {
	if c.renodxOptionsCache == nil {
		c.renodxOptionsCache = make(map[inspect.Arch][]catalog.RenoDXOption, 3)
	}
	if opts, ok := c.renodxOptionsCache[arch]; ok {
		return opts
	}
	opts := c.catalogIdx.ListRenoDXAddons(arch)
	c.renodxOptionsCache[arch] = opts
	return opts
}

func (c *detailControls) setInstalledShaders(packs []fetch.InstalledShaderPack) {
	c.installedShaders = packs
	c.updateReShadeShadersRow()
}
