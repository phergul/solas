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
	home, _ := os.UserHomeDir()
	layers := scanVulkanLayerFiles(home)

	return Info{
		Session:   detectSession(),
		GPUVendor: detectGPUVendor(),
		Tools: Tools{
			Gamescope: hasBinary("gamescope"),
			MangoHud:  hasBinary("mangohud") || hasVulkanLayerIn(layers, "mangohud"),
			GameMode:  hasBinary("gamemoderun"),
			LSFGVK:    detectLSFGVK(layers, home),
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
	entries, err := os.ReadDir("/sys/class/drm")
	if err != nil || len(entries) == 0 {
		return GPUUnknown
	}

	var (
		bestVendor   = GPUUnknown
		bestPriority = 0
	)

	for _, entry := range entries {
		name := entry.Name()
		if !isDRMCardName(name) {
			continue
		}
		deviceDir := filepath.Join("/sys/class/drm", name, "device")
		raw, err := os.ReadFile(filepath.Join(deviceDir, "vendor"))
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
		if bootRaw, err := os.ReadFile(filepath.Join(deviceDir, "boot_vga")); err == nil && strings.TrimSpace(string(bootRaw)) == "1" {
			priority++
		}

		if priority > bestPriority {
			bestPriority = priority
			bestVendor = vendor
		}
	}

	return bestVendor
}

func isDRMCardName(name string) bool {
	rest, ok := strings.CutPrefix(name, "card")
	if !ok || rest == "" {
		return false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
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

func detectLSFGVK(layers []string, home string) bool {
	if hasVulkanLayerIn(layers, "lsfg") {
		return true
	}
	if hasBinary("lsfg-vk") || hasBinary("lsfg-vk-ui") {
		return true
	}
	return hasLibrary("liblsfg-vk.so", home)
}

func hasVulkanLayerIn(layers []string, needle string) bool {
	needle = strings.ToLower(needle)
	for _, name := range layers {
		if strings.Contains(name, needle) {
			return true
		}
	}
	return false
}

func scanVulkanLayerFiles(home string) []string {
	var (
		files   []string
		seenDir = make(map[string]bool)
	)
	for _, dir := range vulkanLayerDirs(home) {
		clean := filepath.Clean(dir)
		if seenDir[clean] {
			continue
		}
		seenDir[clean] = true

		entries, err := os.ReadDir(clean)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := strings.ToLower(entry.Name())
			if strings.HasSuffix(name, ".json") {
				files = append(files, name)
			}
		}
	}
	return files
}

func vulkanLayerDirs(home string) []string {
	var dirs []string

	for _, envVar := range []string{"VK_LAYER_PATH", "VK_ADD_LAYER_PATH"} {
		for _, dir := range filepath.SplitList(os.Getenv(envVar)) {
			if dir != "" {
				dirs = append(dirs, dir)
			}
		}
	}

	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if dataHome == "" && home != "" {
		dataHome = filepath.Join(home, ".local", "share")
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

func hasLibrary(filename, home string) bool {
	libDirs := []string{
		"/usr/lib",
		"/usr/lib64",
		"/usr/local/lib",
		"/usr/local/lib64",
	}
	if home != "" {
		libDirs = append(libDirs, filepath.Join(home, ".local", "lib"))
	}

	for _, dir := range libDirs {
		if _, err := os.Stat(filepath.Join(dir, filename)); err == nil {
			return true
		}
	}
	return false
}
