package ui

import (
	"fmt"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/planner"
)

func (c *detailControls) refreshRenoDXData(configuredAddon string, match *catalog.RenoDXMatch) {
	c.currentRenoDX = match
	if strings.TrimSpace(configuredAddon) != "" || c.userRenoDXOverride == "" {
		c.userRenoDXOverride = catalog.DeriveRenoDXOverride(configuredAddon, match)
	}
	c.renodxOptions = c.cachedRenoDXOptions(c.currentArch)
	c.updateRenoDXAddonRow()
}

func (c *detailControls) updateRenoDX(enabled bool, configuredAddon string, match *catalog.RenoDXMatch) {
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	c.refreshRenoDXData(configuredAddon, match)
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
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("Automatic (%s, Generic %s)", c.currentRenoDX.AddonName, c.currentRenoDX.EngineLabel()))
	case c.currentRenoDX != nil:
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("Automatic (%s)", c.currentRenoDX.AddonName))
	case hasOptions:
		c.rowModRenoDXAddon.SetSubtitle("None selected")
	case !c.catalogIdx.HasRenoDXData():
		c.rowModRenoDXAddon.SetSubtitle("Open Preferences and click Check for Updates to fetch addons")
	default:
		c.rowModRenoDXAddon.SetSubtitle("No catalog addons available")
	}

	if c.btnRenoDXAddonReset != nil {
		c.btnRenoDXAddonReset.SetVisible(c.userRenoDXOverride != "")
	}
	if c.btnRenoDXBrowse != nil {
		c.btnRenoDXBrowse.SetVisible(len(c.renodxOptions) > 0)
	}
}

func (c *detailControls) updateRenoDXRowSubtitle(enabled bool) {
	if c.rowModRenoDX == nil {
		return
	}
	hasCatalogOptions := len(c.renodxOptions) > 0
	catalogLoaded := c.catalogIdx.HasRenoDXData()
	switch {
	case c.userRenoDXOverride != "":
		c.rowModRenoDX.SetSubtitle(fmt.Sprintf("%s (Override)", c.userRenoDXOverride))
		c.rowModRenoDX.SetSensitive(true)
	case c.currentRenoDX != nil && c.currentRenoDX.Generic:
		c.rowModRenoDX.SetSubtitle(fmt.Sprintf("%s (Generic %s)", c.currentRenoDX.AddonName, c.currentRenoDX.EngineLabel()))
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
	case !catalogLoaded:
		c.rowModRenoDX.SetSubtitle("Catalog not loaded (open Preferences to check for updates)")
		c.rowModRenoDX.SetSensitive(enabled)
	case enabled:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(true)
	default:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(false)
	}
}

func (c *detailControls) refreshLumaData(configuredMod string, match *catalog.LumaMatch) {
	c.currentLuma = match
	if strings.TrimSpace(configuredMod) != "" || c.userLumaOverride == "" {
		c.userLumaOverride = catalog.DeriveLumaOverride(configuredMod, match)
	}
}

func (c *detailControls) updateLuma(enabled bool, configuredMod string, match *catalog.LumaMatch) {
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	c.refreshLumaData(configuredMod, match)
	c.updateLumaRowSubtitle(enabled)
}

func (c *detailControls) updateLumaRowSubtitle(enabled bool) {
	if c.rowModLuma == nil {
		return
	}
	catalogLoaded := c.catalogIdx.HasLumaData()
	switch {
	case c.userLumaOverride != "":
		c.rowModLuma.SetSubtitle(fmt.Sprintf("%s (Override)", c.userLumaOverride))
		c.rowModLuma.SetSensitive(true)
	case c.currentLuma != nil && c.currentLuma.Generic:
		c.rowModLuma.SetSubtitle(fmt.Sprintf("%s (Generic %s)", c.currentLuma.AssetName, c.currentLuma.EngineLabel()))
		c.rowModLuma.SetSensitive(true)
	case c.currentLuma != nil:
		c.rowModLuma.SetSubtitle(c.currentLuma.AssetName)
		c.rowModLuma.SetSensitive(true)
	case !catalogLoaded:
		c.rowModLuma.SetSubtitle("Catalog not loaded (open Preferences to check for updates)")
		c.rowModLuma.SetSensitive(enabled)
	case enabled:
		c.rowModLuma.SetSubtitle("No matching release in catalog")
		c.rowModLuma.SetSensitive(true)
	default:
		c.rowModLuma.SetSubtitle("No matching release in catalog")
		c.rowModLuma.SetSensitive(false)
	}
}

func (c *detailControls) currentModsSelection() config.ModsConfig {
	mods := config.ModsConfig{
		ReShade:    c.userReShadeMode,
		RenoDX:     c.isRenoDXActive(),
		Luma:       c.isLumaActive(),
		OptiScaler: c.isOptiScalerActive(),
		SpecialK:   c.isSpecialKActive(),
	}
	if c.rowModAltProxy != nil {
		mods.AltProxyFallback = c.rowModAltProxy.GetActive()
	}
	if c.rowModOptiScalerNVAPI != nil {
		mods.DLSSSpoofing = c.rowModOptiScalerNVAPI.GetActive()
	}
	return mods
}

func (c *detailControls) syncModSensitivity() {
	mods := c.currentModsSelection()
	state := planner.EvaluateMods(mods, c.currentAnalysis, c.hostInfo)

	if c.rowModOptiScaler != nil {
		c.rowModOptiScaler.SetSubtitle(state.OptiScalerSubtitle)
		if c.rowModAltProxy != nil {
			c.rowModAltProxy.SetSensitive(state.AltProxySensitive)
		}
		if c.rowModOptiScalerNVAPI != nil {
			if !state.DLSSSpoofAllowed {
				c.rowModOptiScalerNVAPI.SetActive(false)
				c.rowModOptiScalerNVAPI.SetSensitive(false)
			} else {
				c.rowModOptiScalerNVAPI.SetSensitive(mods.OptiScaler)
			}
			c.rowModOptiScalerNVAPI.SetSubtitle(state.DLSSSpoofSubtitle)
		}
	}

	c.updateRenoDXRowSubtitle(mods.RenoDX)
	c.updateLumaRowSubtitle(mods.Luma)

	if c.rowModReShade != nil {
		if state.ReShadeForcedAddon {
			c.rowModReShade.SetSelected(reshadeIndexAddon)
			c.rowModReShade.SetSensitive(false)
			c.rowModReShade.SetSubtitle("Addon Support required by " + state.ReShadeForcedBy)
		} else {
			c.rowModReShade.SetSelected(reshadeModeToIndex(c.userReShadeMode))
			c.rowModReShade.SetSensitive(true)
			c.rowModReShade.SetSubtitle("Post-processing shader proxy + d3dcompiler_47.dll")
		}
	}
	c.updateReShadeShadersRow()
}

func (c *detailControls) updateReShadeShadersRow() {
	if c.rowModReShadeShaders == nil {
		return
	}
	n := len(c.installedShaders)
	switch n {
	case 0:
		c.rowModReShadeShaders.SetSubtitle("No shader packs installed")
	case 1:
		c.rowModReShadeShaders.SetSubtitle("1 pack installed")
	default:
		c.rowModReShadeShaders.SetSubtitle(fmt.Sprintf("%d packs installed", n))
	}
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

func (c *detailControls) isRenoDXActive() bool {
	return c.rowModRenoDX != nil && c.rowModRenoDX.GetEnableExpansion()
}

func (c *detailControls) isLumaActive() bool {
	return c.rowModLuma != nil && c.rowModLuma.GetActive()
}

func (c *detailControls) isOptiScalerActive() bool {
	return c.rowModOptiScaler != nil && c.rowModOptiScaler.GetEnableExpansion()
}

func (c *detailControls) isSpecialKActive() bool {
	return c.rowModSpecialK != nil && c.rowModSpecialK.GetActive()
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
