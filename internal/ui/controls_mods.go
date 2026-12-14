package ui

import (
	"fmt"
	"strings"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
)

func (c *detailControls) updateRenoDX(enabled bool, configuredAddon string, match *catalog.RenoDXMatch) {
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	c.currentRenoDX = match
	if strings.TrimSpace(configuredAddon) != "" || c.userRenoDXOverride == "" {
		c.userRenoDXOverride = catalog.DeriveRenoDXOverride(configuredAddon, match)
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
		c.rowModRenoDXAddon.SetSubtitle(fmt.Sprintf("Automatic (%s, Generic %s)", c.currentRenoDX.AddonName, c.currentRenoDX.EngineLabel()))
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
	case enabled:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(true)
	default:
		c.rowModRenoDX.SetSubtitle("No matching addon in catalog")
		c.rowModRenoDX.SetSensitive(false)
	}
}

func (c *detailControls) syncModSensitivity() {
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
	c.updateReShadeShadersRow()
}

func (c *detailControls) updateReShadeShadersRow() {
	if c.rowModReShadeShaders == nil {
		return
	}
	active := c.isRenoDXActive() || c.selectedReShadeMode() != config.ReShadeOff
	c.rowModReShadeShaders.SetVisible(active)
	if !active {
		return
	}
	n := len(c.installedShaders)
	switch n {
	case 0:
		c.rowModReShadeShaders.SetSubtitle("No shader packs installed (open Preferences to install)")
	case 1:
		c.rowModReShadeShaders.SetSubtitle(fmt.Sprintf("1 pack installed (%s)", c.installedShaders[0].Name))
	default:
		names := make([]string, 0, min(n, 3))
		for i := range min(n, 3) {
			names = append(names, c.installedShaders[i].Name)
		}
		summary := strings.Join(names, ", ")
		if n > 3 {
			summary += fmt.Sprintf(", +%d more", n-3)
		}
		c.rowModReShadeShaders.SetSubtitle(fmt.Sprintf("%d packs installed (%s)", n, summary))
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

func (c *detailControls) isOptiScalerActive() bool {
	return c.rowModOptiScaler != nil && c.rowModOptiScaler.GetEnableExpansion()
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
