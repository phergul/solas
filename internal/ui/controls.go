package ui

import (
	"math"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/fetch"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

const (
	hdrIndexOff       uint32 = 0
	hdrIndexWayland   uint32 = 1
	hdrIndexGamescope uint32 = 2

	reshadeIndexOff      uint32 = 0
	reshadeIndexStandard uint32 = 1
	reshadeIndexAddon    uint32 = 2
)

// detailControls binds Display/HDR, Runtime, and Mod preference widgets and retains their signal closures.
type detailControls struct {
	hostInfo      host.Info
	onChanged     func()
	onOpenShaders func()
	populating    bool

	// User-explicit values preserved while implied by another setting (e.g. HDR Mode or RenoDX).
	userWaylandDriver    bool
	userGamescopeEnabled bool
	userReShadeMode      config.ReShadeMode
	wasGamescopeImplied  bool
	catalogIdx           catalog.Index
	installedShaders     []fetch.InstalledShaderPack
	currentAppID         string
	currentArch          inspect.Arch
	currentDLSSOnly      bool
	currentRenoDX        *catalog.RenoDXMatch
	userRenoDXOverride   string
	renodxOptions        []catalog.RenoDXOption

	picker *renoDXPickerDialog

	rowHDRMode       *adw.ComboRow
	rowWaylandDriver *adw.SwitchRow
	rowGamescope     *adw.ExpanderRow
	rowGSWidth       *adw.SpinRow
	rowGSHeight      *adw.SpinRow
	rowGSHz          *adw.SpinRow
	rowGSVRR         *adw.SwitchRow

	rowNTSync    *adw.SwitchRow
	rowFSR4      *adw.SwitchRow
	rowGameMode  *adw.SwitchRow
	rowMangoHud  *adw.SwitchRow
	rowLSFGVK    *adw.SwitchRow
	rowExtraEnv      *adw.EntryRow
	rowExtraArgs     *adw.EntryRow
	appliedExtraEnv  string
	appliedExtraArgs string

	rowModReShade         *adw.ComboRow
	rowModReShadeShaders  *adw.ActionRow
	rowModRenoDX          *adw.ExpanderRow
	btnRenoDXBrowse       *gtk.Button
	rowModRenoDXAddon     *adw.ActionRow
	btnRenoDXAddonReset   *gtk.Button
	rowModOptiScaler      *adw.ExpanderRow
	rowModAltProxy        *adw.SwitchRow
	rowModOptiScalerNVAPI *adw.SwitchRow

	// Retained GTK/GObject callback closures so Go GC cannot collect active handlers.
	notifyCallbacks     []*func(gobject.Object, uintptr)
	entryCallbacks      []*func(adw.EntryRow)
	focusControllers    []*gtk.EventControllerFocus
	focusLeaveCallbacks []*func(gtk.EventControllerFocus)
	cbOpenShaders       func(adw.ActionRow)
	cbRenoDXPick        func(adw.ActionRow)
	cbRenoDXBrowse      func(gtk.Button)
	cbRenoDXResetPick   func(gtk.Button)
}

func newDetailControls(builder *gtk.Builder, parentWindow *adw.ApplicationWindow, hostInfo host.Info, onChanged func(), onOpenShaders func()) *detailControls {
	c := &detailControls{
		hostInfo:      hostInfo,
		onChanged:     onChanged,
		onOpenShaders: onOpenShaders,
		picker:        newRenoDXPickerDialog(builder, parentWindow),
	}

	c.rowHDRMode = getComboRow(builder, "row_hdr_mode")
	c.rowWaylandDriver = getSwitchRow(builder, "row_wayland_driver")
	c.rowGamescope = getExpanderRow(builder, "row_gamescope")
	c.rowGSWidth = getSpinRow(builder, "row_gs_width")
	c.rowGSHeight = getSpinRow(builder, "row_gs_height")
	c.rowGSHz = getSpinRow(builder, "row_gs_hz")
	c.rowGSVRR = getSwitchRow(builder, "row_gs_vrr")

	c.rowNTSync = getSwitchRow(builder, "row_ntsync")
	c.rowFSR4 = getSwitchRow(builder, "row_fsr4")
	c.rowGameMode = getSwitchRow(builder, "row_gamemode")
	c.rowMangoHud = getSwitchRow(builder, "row_mangohud")
	c.rowLSFGVK = getSwitchRow(builder, "row_lsfgvk")
	c.rowExtraEnv = getEntryRow(builder, "row_extra_env")
	c.rowExtraArgs = getEntryRow(builder, "row_extra_args")

	c.rowModReShade = getComboRow(builder, "row_mod_reshade")
	c.rowModReShadeShaders = getActionRow(builder, "row_mod_reshade_shaders")
	c.rowModRenoDX = getExpanderRow(builder, "row_mod_renodx")
	c.btnRenoDXBrowse = getButton(builder, "btn_renodx_browse")
	c.rowModRenoDXAddon = getActionRow(builder, "row_mod_renodx_addon")
	c.btnRenoDXAddonReset = getButton(builder, "btn_renodx_addon_reset")
	c.rowModOptiScaler = getExpanderRow(builder, "row_mod_optiscaler")
	c.rowModAltProxy = getSwitchRow(builder, "row_mod_alt_proxy")
	c.rowModOptiScalerNVAPI = getSwitchRow(builder, "row_mod_optiscaler_nvapi")

	c.applyHostGating()
	c.wireSignals()

	return c
}

func (c *detailControls) wireSignals() {
	if c.rowHDRMode != nil {
		c.connectProp(&c.rowHDRMode.Object, "selected", func() {
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}
	if c.rowModReShade != nil {
		c.connectProp(&c.rowModReShade.Object, "selected", func() {
			if !c.isRenoDXActive() {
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

	if c.rowWaylandDriver != nil {
		c.connectProp(&c.rowWaylandDriver.Object, "active", func() {
			if c.selectedHDRMode() != config.HDRWayland {
				c.userWaylandDriver = c.rowWaylandDriver.GetActive()
			}
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	for _, sw := range []*adw.SwitchRow{
		c.rowGSVRR,
		c.rowNTSync,
		c.rowFSR4,
		c.rowGameMode,
		c.rowMangoHud,
		c.rowLSFGVK,
		c.rowModAltProxy,
		c.rowModOptiScalerNVAPI,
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

	if c.rowModRenoDX != nil {
		c.connectProp(&c.rowModRenoDX.Object, "enable-expansion", func() {
			if c.rowModRenoDX.GetEnableExpansion() && c.currentRenoDX == nil && c.userRenoDXOverride == "" {
				c.rowModRenoDX.SetExpanded(true)
			}
			c.syncDependentSensitivity()
			c.emitChanged()
		})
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
			c.updateRenoDXAddonRow()
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}
	if c.rowModRenoDXAddon != nil {
		c.cbRenoDXPick = func(_ adw.ActionRow) {
			openRenoDXPicker()
		}
		c.rowModRenoDXAddon.ConnectActivated(&c.cbRenoDXPick)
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
			c.updateRenoDXAddonRow()
			c.syncDependentSensitivity()
			c.emitChanged()
		}
		c.btnRenoDXAddonReset.ConnectClicked(&c.cbRenoDXResetPick)
	}

	if c.rowGamescope != nil {
		c.connectProp(&c.rowGamescope.Object, "enable-expansion", func() {
			if c.selectedHDRMode() != config.HDRGamescope {
				c.userGamescopeEnabled = c.rowGamescope.GetEnableExpansion()
			}
			c.emitChanged()
		})
	}

	for _, sp := range []*adw.SpinRow{c.rowGSWidth, c.rowGSHeight, c.rowGSHz} {
		if sp == nil {
			continue
		}
		c.connectProp(&sp.Object, "value", func() {
			c.emitChanged()
		})
	}

	wireEntry := func(er *adw.EntryRow, target *string) {
		if er == nil {
			return
		}
		cb := func(_ adw.EntryRow) {
			*target = er.GetText()
			c.emitChanged()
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
				c.emitChanged()
			}
		}
		c.focusControllers = append(c.focusControllers, fc)
		c.focusLeaveCallbacks = append(c.focusLeaveCallbacks, &leaveCb)
		fc.ConnectLeave(&leaveCb)
		er.AddController(&fc.EventController)
	}
	wireEntry(c.rowExtraEnv, &c.appliedExtraEnv)
	wireEntry(c.rowExtraArgs, &c.appliedExtraArgs)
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
	if changed {
		c.emitChanged()
	}
}

func (c *detailControls) connectProp(obj *gobject.Object, propName string, handler func()) {
	cb := func(_ gobject.Object, pspecPtr uintptr) {
		if c.populating || pspecPtr == 0 {
			return
		}
		pspec := gobject.ParamSpecNewFromInternalPtr(pspecPtr)
		if pspec == nil || pspec.GetName() != propName {
			return
		}
		handler()
	}
	c.notifyCallbacks = append(c.notifyCallbacks, &cb)
	obj.ConnectNotify(&cb)
}

func (c *detailControls) emitChanged() {
	if c.populating || c.onChanged == nil {
		return
	}
	c.onChanged()
}

func (c *detailControls) setCatalog(idx catalog.Index) {
	c.catalogIdx = idx
}

func (c *detailControls) setInstalledShaders(packs []fetch.InstalledShaderPack) {
	c.installedShaders = packs
	c.updateReShadeShadersRow()
}

func (c *detailControls) populate(cfg config.GameConfig, analysis inspect.Analysis, renodx *catalog.RenoDXMatch) {
	c.populating = true
	defer func() { c.populating = false }()

	c.userWaylandDriver = cfg.WaylandDriver
	c.userGamescopeEnabled = cfg.Gamescope.Enabled
	c.userReShadeMode = cfg.Mods.ReShade
	c.wasGamescopeImplied = false
	c.currentAppID = cfg.AppID
	c.currentArch = analysis.Arch
	c.currentDLSSOnly = analysis.IsDLSSOnly()
	c.currentRenoDX = renodx
	c.userRenoDXOverride = catalog.DeriveRenoDXOverride(cfg.Mods.RenoDXAddon, renodx)

	if c.rowHDRMode != nil {
		c.rowHDRMode.SetSelected(hdrModeToIndex(cfg.HDRMode))
	}
	if c.rowWaylandDriver != nil {
		c.rowWaylandDriver.SetActive(cfg.WaylandDriver)
	}
	if c.rowGamescope != nil {
		c.rowGamescope.SetEnableExpansion(cfg.Gamescope.Enabled)
		c.rowGamescope.SetExpanded(cfg.Gamescope.Enabled)
	}
	if c.rowGSWidth != nil {
		c.rowGSWidth.SetValue(float64(cfg.Gamescope.Width))
	}
	if c.rowGSHeight != nil {
		c.rowGSHeight.SetValue(float64(cfg.Gamescope.Height))
	}
	if c.rowGSHz != nil {
		c.rowGSHz.SetValue(float64(cfg.Gamescope.RefreshRate))
	}
	if c.rowGSVRR != nil {
		c.rowGSVRR.SetActive(cfg.Gamescope.VRR)
	}

	if c.rowNTSync != nil {
		c.rowNTSync.SetActive(cfg.NTSync)
	}
	if c.rowFSR4 != nil {
		c.rowFSR4.SetActive(cfg.FSR4Upgrade)
	}
	if c.rowGameMode != nil {
		c.rowGameMode.SetActive(cfg.GameMode)
	}
	if c.rowMangoHud != nil {
		c.rowMangoHud.SetActive(cfg.MangoHud)
	}
	if c.rowLSFGVK != nil {
		c.rowLSFGVK.SetActive(cfg.LSFGVK)
	}
	c.appliedExtraEnv = config.FormatExtraEnv(cfg.ExtraEnv)
	if c.rowExtraEnv != nil {
		c.rowExtraEnv.SetText(c.appliedExtraEnv)
	}
	c.appliedExtraArgs = config.FormatExtraArgs(cfg.ExtraArgs)
	if c.rowExtraArgs != nil {
		c.rowExtraArgs.SetText(c.appliedExtraArgs)
	}

	if c.rowModReShade != nil {
		c.rowModReShade.SetSelected(reshadeModeToIndex(cfg.Mods.ReShade))
	}
	if c.rowModRenoDX != nil {
		c.rowModRenoDX.SetEnableExpansion(cfg.Mods.RenoDX)
		c.rowModRenoDX.SetExpanded(cfg.Mods.RenoDX && (c.userRenoDXOverride != "" || renodx == nil))
	}
	if c.rowModOptiScaler != nil {
		c.rowModOptiScaler.SetEnableExpansion(cfg.Mods.OptiScaler)
		c.rowModOptiScaler.SetExpanded(cfg.Mods.OptiScaler && (cfg.Mods.AltProxyFallback || cfg.Mods.DLSSSpoofing))
	}
	if c.rowModAltProxy != nil {
		c.rowModAltProxy.SetActive(cfg.Mods.AltProxyFallback)
	}
	if c.rowModOptiScalerNVAPI != nil {
		c.rowModOptiScalerNVAPI.SetActive(cfg.Mods.DLSSSpoofing && c.hostInfo.GPUVendor != host.GPUNVIDIA)
	}

	c.updateRenoDX(cfg.Mods.RenoDX, cfg.Mods.RenoDXAddon, renodx)
	c.syncDependentSensitivity()
}

func (c *detailControls) syncDependentSensitivity() {
	prev := c.populating
	c.populating = true
	defer func() { c.populating = prev }()

	c.syncHDRAndRuntimeSensitivity()
	c.syncModSensitivity()
}

func (c *detailControls) readConfig(appID string, prev config.GameConfig, analysis inspect.Analysis, renodx *catalog.RenoDXMatch) config.GameConfig {
	cfg := config.DefaultGameConfig(appID)
	cfg.HDRMode = c.selectedHDRMode()
	cfg.WaylandDriver = c.userWaylandDriver
	cfg.Gamescope.Enabled = c.userGamescopeEnabled
	if c.rowGSWidth != nil {
		cfg.Gamescope.Width = int(math.Round(c.rowGSWidth.GetValue()))
	}
	if c.rowGSHeight != nil {
		cfg.Gamescope.Height = int(math.Round(c.rowGSHeight.GetValue()))
	}
	if c.rowGSHz != nil {
		cfg.Gamescope.RefreshRate = int(math.Round(c.rowGSHz.GetValue()))
	}
	if c.rowGSVRR != nil {
		cfg.Gamescope.VRR = c.rowGSVRR.GetActive()
	}

	if c.rowNTSync != nil {
		cfg.NTSync = c.rowNTSync.GetActive()
	}
	if c.rowFSR4 != nil {
		cfg.FSR4Upgrade = c.rowFSR4.GetActive()
	}
	if c.rowGameMode != nil {
		cfg.GameMode = c.rowGameMode.GetActive()
	}
	if c.rowMangoHud != nil {
		cfg.MangoHud = c.rowMangoHud.GetActive()
	}
	if c.rowLSFGVK != nil {
		cfg.LSFGVK = c.rowLSFGVK.GetActive()
	}
	if c.rowExtraEnv != nil {
		cfg.ExtraEnv = config.ParseExtraEnv(c.appliedExtraEnv)
	}
	if c.rowExtraArgs != nil {
		cfg.ExtraArgs = config.ParseExtraArgs(c.appliedExtraArgs)
	}

	cfg.Mods.ReShade = c.userReShadeMode
	cfg.Mods.RenoDX = c.isRenoDXActive()
	cfg.Mods.OptiScaler = c.isOptiScalerActive()
	if c.rowModAltProxy != nil {
		cfg.Mods.AltProxyFallback = c.rowModAltProxy.GetActive()
	}
	if c.rowModOptiScalerNVAPI != nil && c.hostInfo.GPUVendor != host.GPUNVIDIA {
		cfg.Mods.DLSSSpoofing = c.rowModOptiScalerNVAPI.GetActive()
	}
	if c.userRenoDXOverride != "" {
		cfg.Mods.RenoDXAddon = c.userRenoDXOverride
	} else if renodx != nil {
		cfg = cfg.WithRenoDXFallback(renodx.AddonName)
	}

	cfg.Mods.ProxyDLL, cfg.Mods.ProxyDLLAuto = planner.ResolvePersistedProxyState(cfg, prev.Mods, analysis)

	cfg.Normalize()
	return cfg
}
