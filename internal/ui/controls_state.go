package ui

import (
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
)

func (c *detailControls) populate(cfg config.GameConfig, analysis inspect.Analysis, renodx *catalog.RenoDXMatch, luma *catalog.LumaMatch) {
	c.populating = true
	defer func() { c.populating = false }()

	c.userReShadeMode = cfg.Mods.ReShade
	c.currentAppID = cfg.AppID
	c.currentAnalysis = analysis
	c.currentArch = analysis.Arch
	c.currentDLSSOnly = analysis.IsDLSSOnly()
	c.currentRenoDX = renodx
	c.userRenoDXOverride = catalog.DeriveRenoDXOverride(cfg.Mods.RenoDXAddon, renodx)
	c.currentLuma = luma
	c.userLumaOverride = catalog.DeriveLumaOverride(cfg.Mods.LumaMod, luma)

	if c.tweaks != nil {
		c.tweaks.populate(cfg, analysis)
	}

	c.appliedExtraEnv = config.FormatExtraEnv(cfg.ExtraEnv)
	if c.rowExtraEnv != nil && c.rowExtraEnv.GetText() != c.appliedExtraEnv {
		c.rowExtraEnv.SetText(c.appliedExtraEnv)
	}
	c.appliedExtraArgs = config.FormatExtraArgs(cfg.ExtraArgs)
	if c.rowExtraArgs != nil && c.rowExtraArgs.GetText() != c.appliedExtraArgs {
		c.rowExtraArgs.SetText(c.appliedExtraArgs)
	}

	if c.rowModReShade != nil {
		if idx := reshadeModeToIndex(cfg.Mods.ReShade); c.rowModReShade.GetSelected() != idx {
			c.rowModReShade.SetSelected(idx)
		}
	}
	if c.rowModRenoDX != nil {
		if c.rowModRenoDX.GetEnableExpansion() != cfg.Mods.RenoDX {
			c.rowModRenoDX.SetEnableExpansion(cfg.Mods.RenoDX)
		}
		wantExpanded := cfg.Mods.RenoDX && (c.userRenoDXOverride != "" || renodx == nil)
		if c.rowModRenoDX.GetExpanded() != wantExpanded {
			c.rowModRenoDX.SetExpanded(wantExpanded)
		}
	}
	if c.rowModLuma != nil && c.rowModLuma.GetActive() != cfg.Mods.Luma {
		c.rowModLuma.SetActive(cfg.Mods.Luma)
	}
	if c.rowModOptiScaler != nil {
		if c.rowModOptiScaler.GetEnableExpansion() != cfg.Mods.OptiScaler {
			c.rowModOptiScaler.SetEnableExpansion(cfg.Mods.OptiScaler)
		}
		wantExpanded := cfg.Mods.OptiScaler && (cfg.Mods.AltProxyFallback || cfg.Mods.DLSSSpoofing)
		if c.rowModOptiScaler.GetExpanded() != wantExpanded {
			c.rowModOptiScaler.SetExpanded(wantExpanded)
		}
	}
	if c.rowModAltProxy != nil && c.rowModAltProxy.GetActive() != cfg.Mods.AltProxyFallback {
		c.rowModAltProxy.SetActive(cfg.Mods.AltProxyFallback)
	}
	if c.rowModOptiScalerNVAPI != nil {
		wantNVAPI := cfg.Mods.DLSSSpoofing && c.hostInfo.GPUVendor != host.GPUNVIDIA
		if c.rowModOptiScalerNVAPI.GetActive() != wantNVAPI {
			c.rowModOptiScalerNVAPI.SetActive(wantNVAPI)
		}
	}
	if c.rowModSpecialK != nil && c.rowModSpecialK.GetActive() != cfg.Mods.SpecialK {
		c.rowModSpecialK.SetActive(cfg.Mods.SpecialK)
	}

	c.populateTargetExe(cfg.TargetExe, analysis, false)
	c.refreshRenoDXData(cfg.Mods.RenoDXAddon, renodx)
	c.refreshLumaData(cfg.Mods.LumaMod, luma)
	c.syncModSensitivity()
}

func (c *detailControls) updateAnalysis(analysis inspect.Analysis, targetExe string, renodx *catalog.RenoDXMatch, _ bool, luma *catalog.LumaMatch, _ bool) {
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	c.currentAnalysis = analysis
	c.currentArch = analysis.Arch
	c.currentDLSSOnly = analysis.IsDLSSOnly()
	c.syncTargetExeSubtitle(targetExe)
	c.refreshRenoDXData(c.userRenoDXOverride, renodx)
	c.refreshLumaData(c.userLumaOverride, luma)
	c.syncDependentSensitivity()
}

func (c *detailControls) syncDependentSensitivity() {
	prev := c.populating
	c.populating = true
	defer func() { c.populating = prev }()

	if c.tweaks != nil {
		c.tweaks.sync(c.currentAnalysis)
	}
	c.syncModSensitivity()
}

func (c *detailControls) readConfig(appID string, prev config.GameConfig, analysis inspect.Analysis, renodx *catalog.RenoDXMatch, luma *catalog.LumaMatch) config.GameConfig {
	cfg := config.DefaultGameConfig(appID)
	cfg.TargetExe = c.selectedTargetExe()
	if c.tweaks != nil {
		cfg.Tweaks = c.tweaks.readConfig()
	}

	if c.rowExtraEnv != nil {
		cfg.ExtraEnv = config.ParseExtraEnv(c.appliedExtraEnv)
	}
	if c.rowExtraArgs != nil {
		cfg.ExtraArgs = config.ParseExtraArgs(c.appliedExtraArgs)
	}

	cfg.Mods.ReShade = c.userReShadeMode
	cfg.Mods.RenoDX = c.isRenoDXActive()
	cfg.Mods.Luma = c.isLumaActive()
	cfg.Mods.OptiScaler = c.isOptiScalerActive()
	cfg.Mods.SpecialK = c.isSpecialKActive()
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
	if c.userLumaOverride != "" {
		cfg.Mods.LumaMod = c.userLumaOverride
	} else if luma != nil {
		cfg = cfg.WithLumaFallback(luma.AssetName)
	}

	cfg.Mods.ProxyDLL, cfg.Mods.ProxyDLLAuto = planner.ResolvePersistedProxyState(cfg, prev.Mods, analysis)

	cfg.Normalize()
	return cfg
}
