package ui

import (
	"fmt"
	"path"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/inspect"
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

func (c *detailControls) syncModSensitivity() {
	specialKActive := c.isSpecialKActive()
	if c.rowModOptiScaler != nil {
		optiActive := c.isOptiScalerActive()
		altProxy := c.rowModAltProxy != nil && c.rowModAltProxy.GetActive()
		isNVIDIA := c.hostInfo.GPUVendor == host.GPUNVIDIA
		dlssSpoof := !isNVIDIA && c.rowModOptiScalerNVAPI != nil && c.rowModOptiScalerNVAPI.GetActive()

		if optiActive {
			var subParts []string
			if specialKActive {
				subParts = append(subParts, "Chained via winmm.dll (under Special K)")
			} else if altProxy {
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
			c.rowModAltProxy.SetSensitive(optiActive && !specialKActive)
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

	renodxActive := c.isRenoDXActive()
	lumaActive := c.isLumaActive()
	c.updateRenoDXRowSubtitle(renodxActive)
	c.updateLumaRowSubtitle(lumaActive)

	if c.rowModReShade != nil {
		if renodxActive || lumaActive {
			c.rowModReShade.SetSelected(reshadeIndexAddon)
			c.rowModReShade.SetSensitive(false)
			switch {
			case renodxActive && lumaActive:
				c.rowModReShade.SetSubtitle("Addon Support required by RenoDX and Luma")
			case lumaActive:
				c.rowModReShade.SetSubtitle("Addon Support required by Luma")
			default:
				c.rowModReShade.SetSubtitle("Addon Support required by RenoDX")
			}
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

func (c *detailControls) populateTargetExe(selectedRel string, analysis inspect.Analysis, preserveExpanded bool) {
	if c.rowModTargetExe == nil {
		return
	}
	prevPop := c.populating
	c.populating = true
	defer func() { c.populating = prevPop }()

	wasExpanded := preserveExpanded && c.rowModTargetExe.GetExpanded()

	for _, row := range c.targetExeChildRows {
		c.rowModTargetExe.Remove(&row.Widget)
	}
	c.targetExeChildRows = nil
	c.targetExeRadios = nil
	clear(c.targetExeByPtr)

	selectedRel = config.NormalizeRelPath(selectedRel)
	c.userTargetExeOverride = selectedRel
	show := len(analysis.Candidates) > 1 || selectedRel != ""
	c.rowModTargetExe.SetVisible(show)
	if !show {
		c.rowModTargetExe.SetExpanded(false)
		if c.btnTargetExeReset != nil {
			c.btnTargetExeReset.SetVisible(false)
		}
		return
	}

	type targetExeOption struct {
		value    string
		title    string
		subtitle string
	}

	autoSub := "Automatically select best game executable"
	if len(analysis.Candidates) > 0 {
		autoSub = formatCandidateFullSummary(analysis.Candidates[0], false)
	} else if analysis.PrimaryRelExe != "" {
		autoSub = analysis.PrimaryRelExe
	}

	opts := make([]targetExeOption, 0, len(analysis.Candidates)+2)
	opts = append(opts, targetExeOption{
		value:    "",
		title:    "Automatic",
		subtitle: autoSub,
	})

	selectedIdx := 0
	matched := selectedRel == ""
	for _, cand := range analysis.Candidates {
		opts = append(opts, targetExeOption{
			value:    cand.RelPath,
			title:    path.Base(cand.RelPath),
			subtitle: formatCandidateDirAndMeta(cand, false),
		})
		if !matched && cand.RelPath == selectedRel {
			selectedIdx = len(opts) - 1
			matched = true
		}
	}
	if !matched {
		for i, cand := range analysis.Candidates {
			if strings.EqualFold(cand.RelPath, selectedRel) {
				selectedIdx = i + 1
				matched = true
				break
			}
		}
	}
	if !matched && selectedRel != "" {
		opts = append(opts, targetExeOption{
			value:    selectedRel,
			title:    path.Base(selectedRel),
			subtitle: selectedRel + " (Not found)",
		})
		selectedIdx = len(opts) - 1
	}

	if c.targetExeByPtr == nil {
		c.targetExeByPtr = make(map[uintptr]string, len(opts))
	}

	var groupRadio *gtk.CheckButton
	for i, opt := range opts {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(opt.title)
		row.SetSubtitle(opt.subtitle)

		radio := gtk.NewCheckButton()
		radio.SetValign(gtk.AlignCenterValue)
		if groupRadio == nil {
			groupRadio = radio
		} else {
			radio.SetGroup(groupRadio)
		}
		if i == selectedIdx {
			radio.SetActive(true)
		}

		c.targetExeByPtr[radio.GoPointer()] = opt.value
		radio.ConnectToggled(&c.cbTargetExeToggled)

		row.AddPrefix(&radio.Widget)
		row.SetActivatableWidget(&radio.Widget)
		c.rowModTargetExe.AddRow(&row.Widget)
		c.targetExeChildRows = append(c.targetExeChildRows, row)
		c.targetExeRadios = append(c.targetExeRadios, radio)
	}

	c.rowModTargetExe.SetExpanded(wasExpanded || (!matched && selectedRel != ""))
	c.syncTargetExeSubtitle(opts[selectedIdx].value)
}

func (c *detailControls) selectedTargetExe() string {
	return c.userTargetExeOverride
}

func (c *detailControls) syncTargetExeSubtitle(selectedRel string) {
	if c.rowModTargetExe == nil {
		return
	}
	selectedRel = config.NormalizeRelPath(selectedRel)
	if c.btnTargetExeReset != nil {
		c.btnTargetExeReset.SetVisible(selectedRel != "")
	}
	if selectedRel == "" {
		if len(c.currentAnalysis.Candidates) > 0 {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Automatic)", path.Base(c.currentAnalysis.Candidates[0].RelPath)))
		} else if c.currentAnalysis.PrimaryRelExe != "" {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Automatic)", path.Base(c.currentAnalysis.PrimaryRelExe)))
		} else {
			c.rowModTargetExe.SetSubtitle("Automatic")
		}
		return
	}
	for _, cand := range c.currentAnalysis.Candidates {
		if cand.RelPath == selectedRel || strings.EqualFold(cand.RelPath, selectedRel) {
			c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Override)", path.Base(cand.RelPath)))
			return
		}
	}
	c.rowModTargetExe.SetSubtitle(fmt.Sprintf("%s (Not found)", path.Base(selectedRel)))
}

func formatCandidateDirAndMeta(cand inspect.ExecutableCandidate, allAPIs bool) string {
	dir := path.Dir(cand.RelPath)
	location := "Game root"
	if dir != "" && dir != "." {
		location = dir + "/"
	}
	meta := formatCandidateMeta(cand, allAPIs)
	if meta == "" {
		return location
	}
	return fmt.Sprintf("%s (%s)", location, meta)
}

func formatCandidateFullSummary(cand inspect.ExecutableCandidate, allAPIs bool) string {
	meta := formatCandidateMeta(cand, allAPIs)
	if meta == "" {
		return cand.RelPath
	}
	return fmt.Sprintf("%s (%s)", cand.RelPath, meta)
}

func formatCandidateMeta(cand inspect.ExecutableCandidate, allAPIs bool) string {
	var meta []string
	if cand.IsNativeLinux {
		meta = append(meta, "Native Linux")
	} else if cand.Arch != "" && cand.Arch != inspect.ArchUnknown {
		meta = append(meta, string(cand.Arch))
	}
	if len(cand.GraphicsAPIs) > 0 {
		if allAPIs {
			meta = append(meta, joinStringTypes(cand.GraphicsAPIs, ""))
		} else {
			meta = append(meta, string(cand.GraphicsAPIs[0]))
		}
	}
	return strings.Join(meta, ", ")
}
