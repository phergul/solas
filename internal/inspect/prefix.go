package inspect

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

const (
	// minMSVCP140Minor is the minimum VC++ 2022 runtime minor version (14.40) required by
	// MSVC 17.10+ binaries that use the constexpr std::mutex constructor (Luma, modern RenoDX).
	minMSVCP140Major = 14
	minMSVCP140Minor = 40

	maxPrefixRsrcBytes   = 4 << 20 // 4 MiB safety cap for reading PE .rsrc section
	vsFixedFileInfoSize  = 52
	vsFixedFileInfoVer1  = 0x00010000
	vsFixedFileInfoMagic = 0xFEEF04BD
)

// InspectPrefixVCRuntime inspects a Proton prefix's msvcp140.dll FileVersion without modifying
// any files. It returns the parsed version string and whether the runtime is older than 14.40
// (which causes null-dereference crashes in _Mtx_lock for MSVC 17.10+ ReShade addons).
// Missing prefixes, missing DLLs, or unreadable files return ("", false).
func InspectPrefixVCRuntime(prefixPath string, arch Arch) (version string, outdated bool) {
	pfx := strings.TrimSpace(prefixPath)
	if pfx == "" {
		return "", false
	}

	sysDir := "system32"
	if arch == ArchX86 {
		sysDir = "syswow64"
	}
	dllPath := filepath.Join(pfx, "drive_c", "windows", sysDir, "msvcp140.dll")

	major, minor, build, rev, ok := readPEFileVersion(dllPath)
	if !ok {
		return "", false
	}
	ver := fmt.Sprintf("%d.%d.%d.%d", major, minor, build, rev)
	isOutdated := major < minMSVCP140Major || (major == minMSVCP140Major && minor < minMSVCP140Minor)
	return ver, isOutdated
}

func readPEFileVersion(path string) (major, minor, build, rev uint16, ok bool) {
	f, err := pe.Open(path)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	defer f.Close()

	sec := f.Section(".rsrc")
	if sec == nil {
		return 0, 0, 0, 0, false
	}

	data, err := io.ReadAll(io.LimitReader(sec.Open(), maxPrefixRsrcBytes))
	if err != nil || len(data) < vsFixedFileInfoSize {
		return 0, 0, 0, 0, false
	}

	var sig [4]byte
	binary.LittleEndian.PutUint32(sig[:], vsFixedFileInfoMagic)

	search := data
	for len(search) >= vsFixedFileInfoSize {
		idx := bytes.Index(search, sig[:])
		if idx < 0 || idx+vsFixedFileInfoSize > len(search) {
			return 0, 0, 0, 0, false
		}
		block := search[idx:]
		strucVer := binary.LittleEndian.Uint32(block[4:8])
		if strucVer == vsFixedFileInfoVer1 {
			ms := binary.LittleEndian.Uint32(block[8:12])
			ls := binary.LittleEndian.Uint32(block[12:16])
			return uint16(ms >> 16), uint16(ms & 0xffff), uint16(ls >> 16), uint16(ls & 0xffff), true
		}
		search = block[4:]
	}
	return 0, 0, 0, 0, false
}
