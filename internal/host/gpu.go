package host

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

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

	discrete := pciClass == "0x030200"
	if !discrete {
		switch vendor {
		case GPUNVIDIA:
			discrete = true
		case GPUIntel:
			// Discrete Intel Arc GPUs expose local device memory (lmem) or non-VGA display class.
			if parseUintFile(filepath.Join(deviceDir, "lmem_total_bytes")) > 0 || pciClass == "0x038000" {
				discrete = true
			}
		case GPUAMD:
			discrete = isDiscreteAMD(deviceDir)
		}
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

func isDiscreteAMD(deviceDir string) bool {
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
