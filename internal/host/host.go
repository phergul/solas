package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// SessionType represents the active Linux display server session.
type SessionType string

const (
	SessionWayland SessionType = "Wayland"
	SessionX11     SessionType = "X11"
	SessionUnknown SessionType = "Unknown"
)

// GPUVendor represents the detected primary GPU hardware vendor.
type GPUVendor string

const (
	GPUAMD     GPUVendor = "AMD"
	GPUNVIDIA  GPUVendor = "NVIDIA"
	GPUIntel   GPUVendor = "Intel"
	GPUUnknown GPUVendor = "Unknown"
)

// Tools records availability of optional Linux gaming host tools.
type Tools struct {
	Gamescope bool
	MangoHud  bool
	GameMode  bool
	LSFGVK    bool
}

// Info holds read-only host environment probe results.
type Info struct {
	Session   SessionType
	GPUVendor GPUVendor
	Tools     Tools
}

// Detect inspects the current Linux host environment without mutating state.
func Detect() Info {
	return Info{
		Session:   detectSession(),
		GPUVendor: detectGPUVendor(),
		Tools: Tools{
			Gamescope: hasBinary("gamescope"),
			MangoHud:  hasBinary("mangohud") || hasVulkanLayer("mangohud"),
			GameMode:  hasBinary("gamemoderun"),
			LSFGVK:    detectLSFGVK(),
		},
	}
}

func detectSession() SessionType {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("XDG_SESSION_TYPE"))) {
	case "wayland":
		return SessionWayland
	case "x11":
		return SessionX11
	}

	if strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != "" {
		return SessionWayland
	}
	if strings.TrimSpace(os.Getenv("DISPLAY")) != "" {
		return SessionX11
	}
	return SessionUnknown
}

func detectGPUVendor() GPUVendor {
	matches, err := filepath.Glob("/sys/class/drm/card[0-9]*/device/vendor")
	if err != nil || len(matches) == 0 {
		return GPUUnknown
	}

	var (
		bestVendor   = GPUUnknown
		bestPriority = 0
	)

	for _, vendorPath := range matches {
		raw, err := os.ReadFile(vendorPath)
		if err != nil {
			continue
		}
		vendor := parsePCIVendor(strings.TrimSpace(string(raw)))
		if vendor == GPUUnknown {
			continue
		}

		// Prefer discrete vendors (AMD/NVIDIA) over integrated Intel,
		// and prefer boot_vga=1 when vendors have equal priority.
		priority := 1
		if vendor == GPUAMD || vendor == GPUNVIDIA {
			priority = 3
		}
		bootPath := filepath.Join(filepath.Dir(vendorPath), "boot_vga")
		if bootRaw, err := os.ReadFile(bootPath); err == nil && strings.TrimSpace(string(bootRaw)) == "1" {
			priority++
		}

		if priority > bestPriority {
			bestPriority = priority
			bestVendor = vendor
		}
	}

	return bestVendor
}

func parsePCIVendor(hexID string) GPUVendor {
	switch strings.ToLower(hexID) {
	case "0x1002":
		return GPUAMD
	case "0x10de":
		return GPUNVIDIA
	case "0x8086":
		return GPUIntel
	default:
		return GPUUnknown
	}
}

func hasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func detectLSFGVK() bool {
	if hasVulkanLayer("lsfg") {
		return true
	}
	if hasBinary("lsfg-vk") || hasBinary("lsfg-vk-ui") {
		return true
	}
	return hasLibrary("liblsfg-vk.so")
}

func hasVulkanLayer(needle string) bool {
	needle = strings.ToLower(needle)
	for _, dir := range vulkanLayerDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := strings.ToLower(entry.Name())
			if strings.HasSuffix(name, ".json") && strings.Contains(name, needle) {
				return true
			}
		}
	}
	return false
}

func vulkanLayerDirs() []string {
	var dirs []string

	for _, envVar := range []string{"VK_LAYER_PATH", "VK_ADD_LAYER_PATH"} {
		for _, dir := range filepath.SplitList(os.Getenv(envVar)) {
			if dir != "" {
				dirs = append(dirs, dir)
			}
		}
	}

	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if dataHome == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dataHome = filepath.Join(home, ".local", "share")
		}
	}
	if dataHome != "" {
		dirs = append(dirs,
			filepath.Join(dataHome, "vulkan", "implicit_layer.d"),
			filepath.Join(dataHome, "vulkan", "explicit_layer.d"),
		)
	}

	dirs = append(dirs,
		"/usr/local/share/vulkan/implicit_layer.d",
		"/usr/local/share/vulkan/explicit_layer.d",
		"/usr/share/vulkan/implicit_layer.d",
		"/usr/share/vulkan/explicit_layer.d",
		"/etc/vulkan/implicit_layer.d",
		"/etc/vulkan/explicit_layer.d",
	)

	return dirs
}

func hasLibrary(filename string) bool {
	libDirs := []string{
		"/usr/lib",
		"/usr/lib64",
		"/usr/local/lib",
		"/usr/local/lib64",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		libDirs = append(libDirs, filepath.Join(home, ".local", "lib"))
	}

	for _, dir := range libDirs {
		if _, err := os.Stat(filepath.Join(dir, filename)); err == nil {
			return true
		}
	}
	return false
}
