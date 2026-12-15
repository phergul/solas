package inspect

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

// PEInfo holds architecture and imported DLL metadata extracted from a PE binary.
type PEInfo struct {
	Arch         Arch
	ImportedDLLs []string
}

// InspectPE opens a Windows PE executable or DLL and extracts its architecture
// and imported DLL names (both standard and delay-loaded imports).
func InspectPE(path string) (PEInfo, error) {
	rawFile, err := os.Open(path)
	if err != nil {
		return PEInfo{}, err
	}
	defer rawFile.Close()

	f, err := pe.NewFile(rawFile)
	if err != nil {
		return PEInfo{}, err
	}

	info := PEInfo{
		Arch:         ArchFromMachine(f.FileHeader.Machine),
		ImportedDLLs: readPEImportedDLLs(f, rawFile),
	}
	return info, nil
}

// inspectPEArch validates a PE binary and reads only its architecture without parsing import tables.
func inspectPEArch(path string) (Arch, error) {
	rawFile, err := os.Open(path)
	if err != nil {
		return ArchUnknown, err
	}
	defer rawFile.Close()

	f, err := pe.NewFile(rawFile)
	if err != nil {
		return ArchUnknown, err
	}
	return ArchFromMachine(f.FileHeader.Machine), nil
}

// ArchFromMachine maps a PE COFF Machine header field to an Arch value.
func ArchFromMachine(machine uint16) Arch {
	switch machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		return ArchX64
	case pe.IMAGE_FILE_MACHINE_I386:
		return ArchX86
	case pe.IMAGE_FILE_MACHINE_ARM64:
		return ArchARM64
	default:
		return ArchUnknown
	}
}

// readPEImportedDLLs parses both IMAGE_DIRECTORY_ENTRY_IMPORT and
// IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT directly via ReaderAt offsets (Go's stdlib
// pe.File.ImportedLibraries is an unimplemented stub returning nil).
func readPEImportedDLLs(f *pe.File, ra io.ReaderAt) []string {
	var (
		importDir pe.DataDirectory
		delayDir  pe.DataDirectory
		imageBase uint64
	)

	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		imageBase = oh.ImageBase
		if len(oh.DataDirectory) > pe.IMAGE_DIRECTORY_ENTRY_IMPORT {
			importDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
		}
		if len(oh.DataDirectory) > pe.IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT {
			delayDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT]
		}
	case *pe.OptionalHeader32:
		imageBase = uint64(oh.ImageBase)
		if len(oh.DataDirectory) > pe.IMAGE_DIRECTORY_ENTRY_IMPORT {
			importDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
		}
		if len(oh.DataDirectory) > pe.IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT {
			delayDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DELAY_IMPORT]
		}
	default:
		return nil
	}

	seen := make(map[string]struct{})
	addDLL := func(name string) {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" {
			return
		}
		seen[lower] = struct{}{}
	}

	// Standard Import Directory Table: 20-byte IMAGE_IMPORT_DESCRIPTOR entries.
	if importDir.VirtualAddress != 0 {
		const (
			descSize   = 20
			maxEntries = 1024
		)
		if baseOff, avail, ok := rvaToFileOffset(f.Sections, importDir.VirtualAddress); ok && avail >= descSize {
			maxBytes := min(int64(maxEntries*descSize), avail)
			if importDir.Size > 0 && int64(importDir.Size) < maxBytes {
				maxBytes = int64(importDir.Size)
			}
			table := make([]byte, maxBytes)
			n, _ := ra.ReadAt(table, baseOff)
			for off := 0; off+descSize <= n; off += descSize {
				desc := table[off : off+descSize]
				origFirstThunk := binary.LittleEndian.Uint32(desc[0:4])
				nameRVA := binary.LittleEndian.Uint32(desc[12:16])
				firstThunk := binary.LittleEndian.Uint32(desc[16:20])
				if origFirstThunk == 0 && nameRVA == 0 && firstThunk == 0 {
					break
				}
				if nameRVA != 0 {
					if name := readCStringAtRVA(f.Sections, ra, nameRVA); name != "" {
						addDLL(name)
					}
				}
			}
		}
	}

	// Delay-Load Import Directory Table: 32-byte ImgDelayDescr entries.
	if delayDir.VirtualAddress != 0 {
		const (
			descSize   = 32
			maxEntries = 512
		)
		if baseOff, avail, ok := rvaToFileOffset(f.Sections, delayDir.VirtualAddress); ok && avail >= descSize {
			maxBytes := min(int64(maxEntries*descSize), avail)
			if delayDir.Size > 0 && int64(delayDir.Size) < maxBytes {
				maxBytes = int64(delayDir.Size)
			}
			table := make([]byte, maxBytes)
			n, _ := ra.ReadAt(table, baseOff)
			for off := 0; off+descSize <= n; off += descSize {
				desc := table[off : off+descSize]
				attrs := binary.LittleEndian.Uint32(desc[0:4])
				dllNameAddr := binary.LittleEndian.Uint32(desc[4:8])
				if dllNameAddr == 0 {
					break
				}
				nameRVA := dllNameAddr
				if attrs&1 == 0 && uint64(dllNameAddr) > imageBase {
					diff := uint64(dllNameAddr) - imageBase
					if diff > 0xffffffff {
						continue
					}
					nameRVA = uint32(diff)
				}
				if name := readCStringAtRVA(f.Sections, ra, nameRVA); name != "" {
					addDLL(name)
				}
			}
		}
	}

	if len(seen) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(seen))
}

func rvaToFileOffset(sections []*pe.Section, rva uint32) (off, avail int64, ok bool) {
	rva64 := uint64(rva)
	for _, s := range sections {
		va := uint64(s.VirtualAddress)
		span := uint64(max(s.Size, s.VirtualSize))
		if rva64 >= va && rva64 < va+span {
			rel := rva64 - va
			if rel >= uint64(s.Size) {
				return 0, 0, false
			}
			fileOff := uint64(s.Offset) + rel
			remaining := uint64(s.Size) - rel
			if fileOff > 1<<62 || remaining > 1<<62 {
				return 0, 0, false
			}
			return int64(fileOff), int64(remaining), true
		}
	}
	return 0, 0, false
}

func readCStringAtRVA(sections []*pe.Section, ra io.ReaderAt, rva uint32) string {
	off, avail, ok := rvaToFileOffset(sections, rva)
	if !ok || avail <= 0 {
		return ""
	}
	var buf [256]byte
	readLen := min(int64(len(buf)), avail)
	n, err := ra.ReadAt(buf[:readLen], off)
	if n == 0 && err != nil {
		return ""
	}
	slice := buf[:n]
	if idx := bytes.IndexByte(slice, 0); idx >= 0 {
		slice = slice[:idx]
	}
	// Reject non-ASCII garbage from malformed/packed headers.
	for _, b := range slice {
		if b < 0x20 || b > 0x7e {
			return ""
		}
	}
	return string(slice)
}

// DetectAPIsFromImports maps imported PE DLL names to graphics APIs.
func DetectAPIsFromImports(dlls []string) []GraphicsAPI {
	found := make(map[GraphicsAPI]bool)
	for _, dll := range dlls {
		switch strings.ToLower(dll) {
		case "d3d12.dll", "d3d12core.dll":
			found[APIDX12] = true
		case "d3d11.dll":
			found[APIDX11] = true
		case "d3d10.dll", "d3d10_1.dll":
			found[APIDX10] = true
		case "d3d9.dll":
			found[APIDX9] = true
		case "vulkan-1.dll":
			found[APIVulkan] = true
		case "opengl32.dll":
			found[APIOpenGL] = true
		}
	}
	return orderedAPIs(found)
}

// isELFFile checks whether path begins with the Linux ELF magic header.
func isELFFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F'
}
