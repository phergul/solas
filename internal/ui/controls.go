package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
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
	hostInfo   host.Info
	onChanged  func()
	populating bool

	// User-explicit values preserved while implied by another setting (e.g. HDR Mode or RenoDX).
	userWaylandDriver    bool
	userGamescopeEnabled bool
	userReShadeMode      config.ReShadeMode
	wasGamescopeImplied  bool
	catalogIdx           catalog.Index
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
	rowExtraEnv  *adw.EntryRow
	rowExtraArgs *adw.EntryRow

	rowModReShade         *adw.ComboRow
	rowModRenoDX          *adw.ExpanderRow
	rowModRenoDXAddon     *adw.ActionRow
	btnRenoDXAddonReset   *gtk.Button
	rowModOptiScaler      *adw.ExpanderRow
	rowModAltProxy        *adw.SwitchRow
	rowModOptiScalerNVAPI *adw.SwitchRow

	// Retained GTK/GObject callback closures so Go GC cannot collect active handlers.
	notifyCallbacks   []*func(gobject.Object, uintptr)
	entryCallbacks    []*func(adw.EntryRow)
	cbRenoDXPick      func(adw.ActionRow)
	cbRenoDXResetPick func(gtk.Button)
}

func newDetailControls(builder *gtk.Builder, parentWindow *adw.ApplicationWindow, hostInfo host.Info, onChanged func()) *detailControls {
	c := &detailControls{
		hostInfo:  hostInfo,
		onChanged: onChanged,
		picker:    newRenoDXPickerDialog(builder, parentWindow),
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
	c.rowModRenoDX = getExpanderRow(builder, "row_mod_renodx")
	c.rowModRenoDXAddon = getActionRow(builder, "row_mod_renodx_addon")
	c.btnRenoDXAddonReset = getButton(builder, "btn_renodx_addon_reset")
	c.rowModOptiScaler = getExpanderRow(builder, "row_mod_optiscaler")
	c.rowModAltProxy = getSwitchRow(builder, "row_mod_alt_proxy")
	c.rowModOptiScalerNVAPI = getSwitchRow(builder, "row_mod_optiscaler_nvapi")

	c.applyHostGating()
	c.wireSignals()

	return c
}

func (c *detailControls) applyHostGating() {
	if c.rowWaylandDriver != nil {
		if c.hostInfo.Session != host.SessionWayland {
			c.rowWaylandDriver.SetSensitive(false)
			c.rowWaylandDriver.SetSubtitle(fmt.Sprintf("Unavailable: active session is %s", c.hostInfo.Session))
		} else {
			c.rowWaylandDriver.SetSensitive(true)
			c.rowWaylandDriver.SetSubtitle("PROTON_ENABLE_WAYLAND=1")
		}
	}

	if c.rowGamescope != nil {
		if !c.hostInfo.Tools.Gamescope {
			c.rowGamescope.SetSensitive(false)
			c.rowGamescope.SetSubtitle("Unavailable: gamescope not found on host")
		} else {
			c.rowGamescope.SetSensitive(true)
			c.rowGamescope.SetSubtitle("Run game inside a Gamescope micro-compositor")
		}
	}

	if c.rowGameMode != nil {
		if !c.hostInfo.Tools.GameMode {
			c.rowGameMode.SetSensitive(false)
			c.rowGameMode.SetSubtitle("Unavailable: gamemoderun not found on host")
		} else {
			c.rowGameMode.SetSensitive(true)
			c.rowGameMode.SetSubtitle("Wrap launch with gamemoderun")
		}
	}

	if c.rowMangoHud != nil {
		if !c.hostInfo.Tools.MangoHud {
			c.rowMangoHud.SetSensitive(false)
			c.rowMangoHud.SetSubtitle("Unavailable: mangohud not found on host")
		} else {
			c.rowMangoHud.SetSensitive(true)
			c.rowMangoHud.SetSubtitle("Wrap launch with mangohud")
		}
	}

	if c.rowLSFGVK != nil {
		if !c.hostInfo.Tools.LSFGVK {
			c.rowLSFGVK.SetSensitive(false)
			c.rowLSFGVK.SetSubtitle("Unavailable: lsfg-vk layer not found on host")
		} else {
			c.rowLSFGVK.SetSensitive(true)
			c.rowLSFGVK.SetSubtitle("ENABLE_LSFG=1")
		}
	}

	if c.rowFSR4 != nil {
		if c.hostInfo.GPUVendor != host.GPUAMD && c.hostInfo.GPUVendor != host.GPUUnknown {
			c.rowFSR4.SetSubtitle(fmt.Sprintf("PROTON_FSR4_UPGRADE=1 (detected %s GPU; intended for AMD)", c.hostInfo.GPUVendor))
		}
	}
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
	if c.rowModRenoDXAddon != nil {
		c.cbRenoDXPick = func(_ adw.ActionRow) {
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
		c.rowModRenoDXAddon.ConnectActivated(&c.cbRenoDXPick)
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

	for _, er := range []*adw.EntryRow{c.rowExtraEnv, c.rowExtraArgs} {
		if er == nil {
			continue
		}
		cb := func(_ adw.EntryRow) {
			c.emitChanged()
		}
		c.entryCallbacks = append(c.entryCallbacks, &cb)
		er.ConnectApply(&cb)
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

func (c *detailControls) populate(cfg config.GameConfig, analysis inspect.Analysis, renodx *catalog.RenoDXMatch) {
	c.populating = true
	defer func() { c.populating = false }()

	c.userWaylandDriver = cfg.WaylandDriver
	c.userGamescopeEnabled = cfg.Gamescope.Enabled
	c.userReShadeMode = cfg.Mods.ReShade
	c.wasGamescopeImplied = false
	c.currentAppID = cfg.AppID
	c.currentArch = analysis.Arch
	c.currentDLSSOnly = isDLSSOnlyGame(analysis.Upscalers)
	c.currentRenoDX = renodx
	c.userRenoDXOverride = deriveRenoDXOverride(cfg.Mods.RenoDXAddon, renodx)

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
	if c.rowExtraEnv != nil {
		c.rowExtraEnv.SetText(config.FormatExtraEnv(cfg.ExtraEnv))
	}
	if c.rowExtraArgs != nil {
		c.rowExtraArgs.SetText(config.FormatExtraArgs(cfg.ExtraArgs))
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

	c.updateHDRSubtitle(cfg.HDRMode)
	c.updateRenoDX(cfg.Mods.RenoDX, cfg.Mods.RenoDXAddon, renodx)
	c.syncDependentSensitivity()
}

func (c *detailControls) updateRenoDX(enabled bool, configuredAddon string, match *catalog.RenoDXMatch) {
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	c.currentRenoDX = match
	if strings.TrimSpace(configuredAddon) != "" || c.userRenoDXOverride == "" {
		c.userRenoDXOverride = deriveRenoDXOverride(configuredAddon, match)
	}
	c.renodxOptions = c.catalogIdx.ListRenoDXAddons(c.currentArch)
	c.updateRenoDXAddonRow()
	c.updateRenoDXRowSubtitle(enabled)
}

func (c *detailControls) updateRenoDXAddonRow() {
	if c.rowModRenoDXAddon == nil {
		return
	}
	hasOptions := len(c.renodxOptions) > 0 || c.userRenoDXOverride != ""
	c.rowModRenoDXAddon.SetSensitive(hasOptions)

	switch {
	case c.userRenoDXOverride != "":
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("%s (Manual override)", c.userRenoDXOverride))
	case c.currentRenoDX != nil && c.currentRenoDX.Generic:
		engineLabel := c.currentRenoDX.GameName
		if engineLabel == "" {
			engineLabel = "Engine"
		}
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("Automatic (%s, Generic %s)", c.currentRenoDX.AddonName, engineLabel))
	case c.currentRenoDX != nil:
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("Automatic (%s)", c.currentRenoDX.AddonName))
	case hasOptions:
		c.rowModRenoDXAddon.SetSubtitle("None selected")
	default:
		c.rowModRenoDXAddon.SetSubtitle("No catalog addons available")
	}

	if c.btnRenoDXAddonReset != nil {
		c.btnRenoDXAddonReset.SetVisible(c.userRenoDXOverride != "")
	}
}

func (c *detailControls) updateRenoDXRowSubtitle(enabled bool) {
	if c.rowModRenoDX == nil {
		return
	}
	hasCatalogOptions := len(c.renodxOptions) > 0
	switch {
	case c.userRenoDXOverride != "":
		c.rowModRenoDX.SetSubtitle(fmt.Sprintf("%s (Override)", c.userRenoDXOverride))
		c.rowModRenoDX.SetSensitive(true)
	case c.currentRenoDX != nil && c.currentRenoDX.Generic:
		engineLabel := c.currentRenoDX.GameName
		if engineLabel == "" {
			engineLabel = "Engine"
		}
		c.rowModRenoDX.SetSubtitle(fmt.Sprintf("%s (Generic %s)", c.currentRenoDX.AddonName, engineLabel))
		c.rowModRenoDX.SetSensitive(true)
	case c.currentRenoDX != nil:
		sub := c.currentRenoDX.AddonName
		if status := catalog.NormalizeRenoDXStatus(c.currentRenoDX.Status); status != "" {
			sub = fmt.Sprintf("%s (%s)", c.currentRenoDX.AddonName, status)
		}
		c.rowModRenoDX.SetSubtitle(sub)
		c.rowModRenoDX.SetSensitive(true)
	case hasCatalogOptions:
		c.rowModRenoDX.SetSubtitle("No automatic match")
		c.rowModRenoDX.SetSensitive(true)
	case enabled:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(true)
	default:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(false)
	}
}

func (c *detailControls) syncDependentSensitivity() {
	prev := c.populating
	c.populating = true
	defer func() { c.populating = prev }()

	hdr := c.selectedHDRMode()
	c.updateHDRSubtitle(hdr)

	if c.rowWaylandDriver != nil {
		waylandImplied := hdr == config.HDRWayland
		switch {
		case c.hostInfo.Session != host.SessionWayland:
			c.rowWaylandDriver.SetSensitive(false)
			c.rowWaylandDriver.SetActive(waylandImplied || c.userWaylandDriver)
			c.rowWaylandDriver.SetSubtitle(fmt.Sprintf("Unavailable: active session is %s", c.hostInfo.Session))
		case waylandImplied:
			c.rowWaylandDriver.SetActive(true)
			c.rowWaylandDriver.SetSensitive(false)
			c.rowWaylandDriver.SetSubtitle("Enabled automatically by Wayland Native HDR")
		default:
			c.rowWaylandDriver.SetActive(c.userWaylandDriver)
			c.rowWaylandDriver.SetSensitive(true)
			c.rowWaylandDriver.SetSubtitle("PROTON_ENABLE_WAYLAND=1")
		}
	}

	if c.rowGamescope != nil {
		gamescopeImplied := hdr == config.HDRGamescope
		switch {
		case !c.hostInfo.Tools.Gamescope:
			c.rowGamescope.SetSensitive(false)
			c.rowGamescope.SetShowEnableSwitch(true)
			c.rowGamescope.SetEnableExpansion(false)
			c.rowGamescope.SetExpanded(false)
			c.rowGamescope.SetSubtitle("Unavailable: gamescope not found on host")
		case gamescopeImplied:
			// Hide only the enable switch so child Gamescope settings remain editable.
			c.rowGamescope.SetSensitive(true)
			c.rowGamescope.SetShowEnableSwitch(false)
			c.rowGamescope.SetEnableExpansion(true)
			if !c.wasGamescopeImplied {
				c.rowGamescope.SetExpanded(true)
			}
			c.rowGamescope.SetSubtitle("Enabled automatically by Gamescope HDR")
		default:
			c.rowGamescope.SetSensitive(true)
			c.rowGamescope.SetShowEnableSwitch(true)
			c.rowGamescope.SetEnableExpansion(c.userGamescopeEnabled)
			if c.wasGamescopeImplied {
				c.rowGamescope.SetExpanded(c.userGamescopeEnabled)
			}
			c.rowGamescope.SetSubtitle("Run game inside a Gamescope micro-compositor")
		}
		c.wasGamescopeImplied = gamescopeImplied
	}

	if c.rowModOptiScaler != nil {
		optiActive := c.isOptiScalerActive()
		altProxy := c.rowModAltProxy != nil && c.rowModAltProxy.GetActive()
		isNVIDIA := c.hostInfo.GPUVendor == host.GPUNVIDIA
		dlssSpoof := !isNVIDIA && c.rowModOptiScalerNVAPI != nil && c.rowModOptiScalerNVAPI.GetActive()

		if optiActive {
			var subParts []string
			if altProxy {
				subParts = append(subParts, "Alt proxy (winmm.dll)")
			}
			if dlssSpoof {
				subParts = append(subParts, "NVAPI spoofing")
			}
			if len(subParts) == 0 {
				c.rowModOptiScaler.SetSubtitle("Configure upscaler in-game (Insert)")
			} else {
				c.rowModOptiScaler.SetSubtitle(strings.Join(subParts, ", "))
			}
		} else {
			c.rowModOptiScaler.SetSubtitle("Upscaler bridge (DLSS / FSR / XeSS)")
		}
		if c.rowModAltProxy != nil {
			c.rowModAltProxy.SetSensitive(optiActive)
		}
		if c.rowModOptiScalerNVAPI != nil {
			if isNVIDIA {
				c.rowModOptiScalerNVAPI.SetActive(false)
				c.rowModOptiScalerNVAPI.SetSensitive(false)
				c.rowModOptiScalerNVAPI.SetSubtitle("Not needed on NVIDIA GPUs (native NVAPI and DLSS available)")
			} else {
				c.rowModOptiScalerNVAPI.SetSensitive(optiActive)
				if c.currentDLSSOnly {
					c.rowModOptiScalerNVAPI.SetSubtitle("Recommended (DLSS-only game): PROTON_FORCE_NVAPI=1 + bundled fakenvapi")
				} else {
					c.rowModOptiScalerNVAPI.SetSubtitle("PROTON_FORCE_NVAPI=1 + bundled fakenvapi for DLSS-only games")
				}
			}
		}
	}

	if c.rowModReShade != nil && c.rowModRenoDX != nil {
		renodxActive := c.isRenoDXActive()
		c.updateRenoDXRowSubtitle(renodxActive)
		if renodxActive {
			c.rowModReShade.SetSelected(reshadeIndexAddon)
			c.rowModReShade.SetSensitive(false)
			c.rowModReShade.SetSubtitle("Addon Support required by RenoDX")
		} else {
			c.rowModReShade.SetSelected(reshadeModeToIndex(c.userReShadeMode))
			c.rowModReShade.SetSensitive(true)
			c.rowModReShade.SetSubtitle("Post-processing shader proxy + d3dcompiler_47.dll")
		}
	}
}

func (c *detailControls) updateHDRSubtitle(mode config.HDRMode) {
	if c.rowHDRMode == nil {
		return
	}
	switch mode {
	case config.HDRWayland:
		if c.hostInfo.Session != host.SessionWayland {
			c.rowHDRMode.SetSubtitle(fmt.Sprintf("Warning: active session is %s, not Wayland", c.hostInfo.Session))
		} else {
			c.rowHDRMode.SetSubtitle("PROTON_ENABLE_WAYLAND=1 PROTON_ENABLE_HDR=1 DXVK_HDR=1")
		}
	case config.HDRGamescope:
		if !c.hostInfo.Tools.Gamescope {
			c.rowHDRMode.SetSubtitle("Warning: gamescope not found on host")
		} else {
			c.rowHDRMode.SetSubtitle("DXVK_HDR=1 with gamescope --hdr-enabled")
		}
	default:
		c.rowHDRMode.SetSubtitle("Configure HDR environment and wrapper for Proton")
	}
}

func (c *detailControls) selectedHDRMode() config.HDRMode {
	if c.rowHDRMode == nil {
		return config.HDROff
	}
	switch c.rowHDRMode.GetSelected() {
	case hdrIndexWayland:
		return config.HDRWayland
	case hdrIndexGamescope:
		return config.HDRGamescope
	default:
		return config.HDROff
	}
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
		cfg.ExtraEnv = config.ParseExtraEnv(c.rowExtraEnv.GetText())
	}
	if c.rowExtraArgs != nil {
		cfg.ExtraArgs = config.ParseExtraArgs(c.rowExtraArgs.GetText())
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
	switch {
	case c.userRenoDXOverride != "":
		cfg.Mods.RenoDXAddon = c.userRenoDXOverride
	case cfg.Mods.RenoDX && renodx != nil:
		cfg.Mods.RenoDXAddon = renodx.AddonName
	default:
		cfg.Mods.RenoDXAddon = ""
	}

	// Preserve any explicit proxy override, or persist non-default detected proxies
	// (e.g. d3d9.dll / opengl32.dll) so `solas run` stays <2ms without disk scanning.
	if cfg.Mods.AnyEnabled() {
		cfg.Mods.ProxyDLL = prev.Mods.ProxyDLL
		if cfg.Mods.ProxyDLL == "" {
			if detectedProxy := planner.ResolvePrimaryProxy(cfg, analysis); detectedProxy != "dxgi.dll" {
				cfg.Mods.ProxyDLL = detectedProxy
			}
		}
	}

	cfg.Normalize()
	return cfg
}

func (c *detailControls) isRenoDXActive() bool {
	return c.rowModRenoDX != nil && c.rowModRenoDX.GetEnableExpansion()
}

func (c *detailControls) isOptiScalerActive() bool {
	return c.rowModOptiScaler != nil && c.rowModOptiScaler.GetEnableExpansion()
}

func isDLSSOnlyGame(upscalers []inspect.Upscaler) bool {
	hasDLSS := slices.Contains(upscalers, inspect.UpscalerDLSS)
	if !hasDLSS {
		return false
	}
	for _, u := range upscalers {
		switch u {
		case inspect.UpscalerFSR2, inspect.UpscalerFSR3, inspect.UpscalerFSR31, inspect.UpscalerXeSS:
			return false
		}
	}
	return true
}

func deriveRenoDXOverride(configuredAddon string, match *catalog.RenoDXMatch) string {
	addon := strings.TrimSpace(configuredAddon)
	if addon == "" {
		return ""
	}
	if match != nil && strings.EqualFold(addon, match.AddonName) {
		return ""
	}
	return addon
}

func (c *detailControls) selectedReShadeMode() config.ReShadeMode {
	if c.rowModReShade == nil {
		return config.ReShadeOff
	}
	switch c.rowModReShade.GetSelected() {
	case reshadeIndexStandard:
		return config.ReShadeStandard
	case reshadeIndexAddon:
		return config.ReShadeAddon
	default:
		return config.ReShadeOff
	}
}

func reshadeModeToIndex(mode config.ReShadeMode) uint32 {
	switch mode {
	case config.ReShadeStandard:
		return reshadeIndexStandard
	case config.ReShadeAddon:
		return reshadeIndexAddon
	default:
		return reshadeIndexOff
	}
}

func hdrModeToIndex(mode config.HDRMode) uint32 {
	switch mode {
	case config.HDRWayland:
		return hdrIndexWayland
	case config.HDRGamescope:
		return hdrIndexGamescope
	default:
		return hdrIndexOff
	}
}

func getSwitchRow(builder *gtk.Builder, id string) *adw.SwitchRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.SwitchRowNewFromInternalPtr(obj.GoPointer())
}

func getComboRow(builder *gtk.Builder, id string) *adw.ComboRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.ComboRowNewFromInternalPtr(obj.GoPointer())
}

func getExpanderRow(builder *gtk.Builder, id string) *adw.ExpanderRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.ExpanderRowNewFromInternalPtr(obj.GoPointer())
}

func getSpinRow(builder *gtk.Builder, id string) *adw.SpinRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.SpinRowNewFromInternalPtr(obj.GoPointer())
}

func getEntryRow(builder *gtk.Builder, id string) *adw.EntryRow {
	obj := builder.GetObject(id)
	if obj == nil {
		return nil
	}
	return adw.EntryRowNewFromInternalPtr(obj.GoPointer())
}
