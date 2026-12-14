package host

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
			MangoHud:  hasBinary("mangohud"),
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
	return detectGPUVendorFromDRM("/sys/class/drm")
}

func detectGPUVendorFromDRM(drmDir string) GPUVendor {
	entries, err := os.ReadDir(drmDir)
	if err != nil || len(entries) == 0 {
		return GPUUnknown
	}

	type cardEntry struct {
		num  int
		name string
	}
	var cards []cardEntry
	for _, entry := range entries {
		name := entry.Name()
		if n, ok := parseDRMCardNum(name); ok {
			cards = append(cards, cardEntry{num: n, name: name})
		}
	}
	slices.SortFunc(cards, func(a, b cardEntry) int {
		return cmp.Compare(a.num, b.num)
	})

	var (
		bestVendor   = GPUUnknown
		bestPriority = 0
	)

	for _, card := range cards {
		deviceDir := filepath.Join(drmDir, card.name, "device")
		raw, err := os.ReadFile(filepath.Join(deviceDir, "vendor"))
		if err != nil {
			continue
		}
		vendor := parsePCIVendor(strings.TrimSpace(string(raw)))
		if vendor == GPUUnknown {
			continue
		}

		priority := scoreGPUDevice(vendor, deviceDir)
		if priority > bestPriority {
			bestPriority = priority
			bestVendor = vendor
		}
	}

	return bestVendor
}

func scoreGPUDevice(vendor GPUVendor, deviceDir string) int {
	pciClass := strings.ToLower(readTrimmedFile(filepath.Join(deviceDir, "class")))
	bootVGA := readTrimmedFile(filepath.Join(deviceDir, "boot_vga")) == "1"

	discrete := false
	switch vendor {
	case GPUNVIDIA:
		discrete = true
	case GPUIntel:
		// Discrete Intel Arc GPUs expose local device memory (lmem) or non-VGA display/3D class.
		if parseUintFile(filepath.Join(deviceDir, "lmem_total_bytes")) > 0 ||
			pciClass == "0x030200" || pciClass == "0x038000" {
			discrete = true
		}
	case GPUAMD:
		discrete = isDiscreteAMD(deviceDir, pciClass)
	}
	if pciClass == "0x030200" {
		discrete = true
	}

	priority := 2
	if discrete {
		priority = 10
	}
	if bootVGA {
		priority++
	}
	return priority
}

func isDiscreteAMD(deviceDir, pciClass string) bool {
	if pciClass == "0x030200" {
		return true
	}
	vram := parseUintFile(filepath.Join(deviceDir, "mem_info_vram_total"))
	gtt := parseUintFile(filepath.Join(deviceDir, "mem_info_gtt_total"))
	if vram >= 4<<30 {
		return true
	}
	if vram > 0 && vram <= 2<<30 && gtt >= vram*4 {
		return false
	}
	// When VRAM sysfs attributes are unavailable, prefer non-integrated assumption only if VRAM > 2 GiB.
	return vram > 2<<30
}

func readTrimmedFile(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func parseUintFile(path string) uint64 {
	s := readTrimmedFile(path)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseUint(s, 0, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseDRMCardNum(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "card")
	if !ok || rest == "" {
		return 0, false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return n, true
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
	if hasVulkanLayerIn(layers, "lsfg") || hasVulkanLayerIn(layers, "ls_frame_generation") {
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

	addVulkanRoot := func(base string) {
		base = strings.TrimSpace(base)
		if base == "" {
			return
		}
		dirs = append(dirs,
			filepath.Join(base, "vulkan", "implicit_layer.d"),
			filepath.Join(base, "vulkan", "explicit_layer.d"),
		)
	}

	dataHome := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if dataHome == "" && home != "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	addVulkanRoot(dataHome)

	configHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if configHome == "" && home != "" {
		configHome = filepath.Join(home, ".config")
	}
	addVulkanRoot(configHome)

	for _, envVar := range []string{"XDG_DATA_DIRS", "XDG_CONFIG_DIRS"} {
		for _, dir := range filepath.SplitList(os.Getenv(envVar)) {
			addVulkanRoot(dir)
		}
	}

	addVulkanRoot("/usr/local/share")
	addVulkanRoot("/usr/share")
	addVulkanRoot("/etc/xdg")
	addVulkanRoot("/etc")

	return dirs
}

func hasLibrary(filename, home string) bool {
	libDirs := []string{
		"/usr/lib",
		"/usr/lib64",
		"/usr/lib/x86_64-linux-gnu",
		"/usr/lib/aarch64-linux-gnu",
		"/usr/local/lib",
		"/usr/local/lib64",
		"/usr/local/lib/x86_64-linux-gnu",
		"/usr/local/lib/aarch64-linux-gnu",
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
