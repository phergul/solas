package ui

import (
	"fmt"
	"math"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"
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

	rowModReShade    *adw.ComboRow
	rowModRenoDX     *adw.SwitchRow
	rowModOptiScaler *adw.SwitchRow
	rowModAltProxy   *adw.SwitchRow

	// Retained GTK/GObject callback closures so Go GC cannot collect active handlers.
	notifyCallbacks []*func(gobject.Object, uintptr)
	entryCallbacks  []*func(adw.EntryRow)
}

func newDetailControls(builder *gtk.Builder, hostInfo host.Info, onChanged func()) *detailControls {
	c := &detailControls{
		hostInfo:  hostInfo,
		onChanged: onChanged,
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
	c.rowModRenoDX = getSwitchRow(builder, "row_mod_renodx")
	c.rowModOptiScaler = getSwitchRow(builder, "row_mod_optiscaler")
	c.rowModAltProxy = getSwitchRow(builder, "row_mod_alt_proxy")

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
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	for _, sw := range []*adw.SwitchRow{
		c.rowWaylandDriver,
		c.rowGSVRR,
		c.rowNTSync,
		c.rowFSR4,
		c.rowGameMode,
		c.rowMangoHud,
		c.rowLSFGVK,
		c.rowModRenoDX,
		c.rowModOptiScaler,
		c.rowModAltProxy,
	} {
		if sw == nil {
			continue
		}
		c.connectProp(&sw.Object, "active", func() {
			c.syncDependentSensitivity()
			c.emitChanged()
		})
	}

	if c.rowGamescope != nil {
		c.connectProp(&c.rowGamescope.Object, "enable-expansion", func() {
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

func (c *detailControls) populate(cfg config.GameConfig, analysis inspect.Analysis) {
	c.populating = true
	defer func() { c.populating = false }()

	if c.rowHDRMode != nil {
		c.rowHDRMode.SetSelected(hdrModeToIndex(cfg.HDRMode))
	}
	if c.rowWaylandDriver != nil {
		c.rowWaylandDriver.SetActive(cfg.WaylandDriver)
	}
	if c.rowGamescope != nil {
		gsActive := cfg.Gamescope.Enabled || cfg.HDRMode == config.HDRGamescope
		c.rowGamescope.SetEnableExpansion(gsActive)
		c.rowGamescope.SetExpanded(gsActive)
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
		c.rowModRenoDX.SetActive(cfg.Mods.RenoDX)
	}
	if c.rowModOptiScaler != nil {
		c.rowModOptiScaler.SetActive(cfg.Mods.OptiScaler)
	}
	if c.rowModAltProxy != nil {
		c.rowModAltProxy.SetActive(cfg.Mods.AltProxyFallback)
	}

	c.updateHDRSubtitle(cfg.HDRMode)
	c.syncDependentSensitivity()
	_ = analysis
}

func (c *detailControls) syncDependentSensitivity() {
	hdr := c.selectedHDRMode()
	c.updateHDRSubtitle(hdr)

	if hdr == config.HDRGamescope && c.rowGamescope != nil && c.hostInfo.Tools.Gamescope {
		prev := c.populating
		c.populating = true
		c.rowGamescope.SetEnableExpansion(true)
		c.rowGamescope.SetExpanded(true)
		c.populating = prev
	}

	if c.rowModAltProxy != nil && c.rowModOptiScaler != nil {
		c.rowModAltProxy.SetSensitive(c.rowModOptiScaler.GetActive())
	}

	if c.rowModReShade != nil && c.rowModRenoDX != nil {
		if c.rowModRenoDX.GetActive() && c.selectedReShadeMode() != config.ReShadeAddon {
			prev := c.populating
			c.populating = true
			c.rowModReShade.SetSelected(reshadeIndexAddon)
			c.populating = prev
		}
		if c.rowModRenoDX.GetActive() {
			c.rowModReShade.SetSubtitle("Addon Support required by RenoDX")
		} else {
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

func (c *detailControls) readConfig(appID string, prev config.GameConfig, analysis inspect.Analysis) config.GameConfig {
	cfg := config.DefaultGameConfig(appID)
	cfg.HDRMode = c.selectedHDRMode()
	if c.rowWaylandDriver != nil {
		cfg.WaylandDriver = c.rowWaylandDriver.GetActive()
	}
	if c.rowGamescope != nil {
		cfg.Gamescope.Enabled = c.rowGamescope.GetEnableExpansion()
	}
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

	if c.rowModReShade != nil {
		cfg.Mods.ReShade = c.selectedReShadeMode()
	}
	if c.rowModRenoDX != nil {
		cfg.Mods.RenoDX = c.rowModRenoDX.GetActive()
	}
	if c.rowModOptiScaler != nil {
		cfg.Mods.OptiScaler = c.rowModOptiScaler.GetActive()
	}
	if c.rowModAltProxy != nil {
		cfg.Mods.AltProxyFallback = c.rowModAltProxy.GetActive()
	}
	cfg.Mods.RenoDXAddon = prev.Mods.RenoDXAddon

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
