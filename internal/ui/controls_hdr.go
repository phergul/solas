package ui

import (
	"fmt"

	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/host"
)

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

func (c *detailControls) syncHDRAndRuntimeSensitivity() {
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
			c.rowGamescope.SetShowEnableSwitch(!gamescopeImplied)
			c.rowGamescope.SetEnableExpansion(gamescopeImplied || c.userGamescopeEnabled)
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
