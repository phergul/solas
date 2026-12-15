package ui

import (
	"math"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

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
