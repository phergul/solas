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
	info, _, err := inspectPEWithSize(path)
	return info, err
}

// inspectPEWithSize opens a Windows PE binary once, reads its size via fstat,
// and extracts its architecture and imported DLL names in a single parse.
func inspectPEWithSize(path string) (PEInfo, int64, error) {
	rawFile, err := os.Open(path)
	if err != nil {
		return PEInfo{}, 0, err
	}
	defer rawFile.Close()

	var size int64
	if fi, statErr := rawFile.Stat(); statErr == nil && !fi.IsDir() {
		size = fi.Size()
	}

	f, err := pe.NewFile(rawFile)
	if err != nil {
		return PEInfo{}, 0, err
	}

	info := PEInfo{
		Arch:         ArchFromMachine(f.FileHeader.Machine),
		ImportedDLLs: readPEImportedDLLs(f, rawFile),
	}
	return info, size, nil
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

	if importDir.VirtualAddress == 0 && delayDir.VirtualAddress == 0 {
		return nil
	}

	cache := newPEChunkCache(f.Sections, ra)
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
			n := cache.readAt(table, baseOff)
			for off := 0; off+descSize <= n; off += descSize {
				desc := table[off : off+descSize]
				origFirstThunk := binary.LittleEndian.Uint32(desc[0:4])
				nameRVA := binary.LittleEndian.Uint32(desc[12:16])
				firstThunk := binary.LittleEndian.Uint32(desc[16:20])
				if origFirstThunk == 0 && nameRVA == 0 && firstThunk == 0 {
					break
				}
				if nameRVA != 0 {
					if name := readCStringAtRVA(f.Sections, cache, nameRVA); name != "" {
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
			n := cache.readAt(table, baseOff)
			for off := 0; off+descSize <= n; off += descSize {
				desc := table[off : off+descSize]
				attrs := binary.LittleEndian.Uint32(desc[0:4])
				dllNameAddr := binary.LittleEndian.Uint32(desc[4:8])
				if dllNameAddr == 0 {
					break
				}
				nameRVA := dllNameAddr
				if attrs&1 == 0 && uint64(dllNameAddr) > imageBase {
					nameRVA = uint32(uint64(dllNameAddr) - imageBase)
				}
				if name := readCStringAtRVA(f.Sections, cache, nameRVA); name != "" {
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

const (
	peChunkShift      = 16 // 64 KiB
	peChunkSize       = 1 << peChunkShift
	peMaxCachedChunks = 16 // 1 MiB max buffer per PE file
)

type peChunkCache struct {
	ra     io.ReaderAt
	maxOff int64
	chunks map[int64][]byte
	order  []int64
}

func newPEChunkCache(sections []*pe.Section, ra io.ReaderAt) *peChunkCache {
	var maxEnd uint64
	for _, s := range sections {
		end := uint64(s.Offset) + uint64(s.Size)
		if end > maxEnd {
			maxEnd = end
		}
	}
	if maxEnd > 1<<62 {
		maxEnd = 1 << 62
	}
	return &peChunkCache{
		ra:     ra,
		maxOff: int64(maxEnd),
		chunks: make(map[int64][]byte, 2),
	}
}

func (c *peChunkCache) getChunk(chunkIdx int64) []byte {
	if data, ok := c.chunks[chunkIdx]; ok {
		return data
	}
	chunkOff := chunkIdx << peChunkShift
	if chunkOff < 0 || (c.maxOff > 0 && chunkOff >= c.maxOff) {
		return nil
	}
	bufSize := peChunkSize
	if c.maxOff > 0 && c.maxOff-chunkOff < int64(bufSize) {
		bufSize = int(c.maxOff - chunkOff)
	}
	var buf []byte
	if len(c.chunks) >= peMaxCachedChunks && len(c.order) > 0 {
		evict := c.order[0]
		c.order = c.order[1:]
		if old := c.chunks[evict]; cap(old) >= bufSize {
			buf = old[:bufSize]
		}
		delete(c.chunks, evict)
	}
	if buf == nil {
		buf = make([]byte, bufSize)
	}
	n, _ := c.ra.ReadAt(buf, chunkOff)
	data := buf[:n]
	c.chunks[chunkIdx] = data
	c.order = append(c.order, chunkIdx)
	return data
}

func (c *peChunkCache) readAt(dst []byte, off int64) int {
	if off < 0 || len(dst) == 0 {
		return 0
	}
	total := 0
	for total < len(dst) {
		curOff := off + int64(total)
		chunkIdx := curOff >> peChunkShift
		inChunk := int(curOff & (peChunkSize - 1))
		chunk := c.getChunk(chunkIdx)
		if inChunk >= len(chunk) {
			break
		}
		copied := copy(dst[total:], chunk[inChunk:])
		total += copied
		if len(chunk) < peChunkSize && inChunk+copied >= len(chunk) {
			break
		}
	}
	return total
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

func readCStringAtRVA(sections []*pe.Section, cache *peChunkCache, rva uint32) string {
	off, avail, ok := rvaToFileOffset(sections, rva)
	if !ok || avail <= 0 {
		return ""
	}
	readLen := int(min(int64(256), avail))

	chunkIdx := off >> peChunkShift
	inChunk := int(off & (peChunkSize - 1))
	chunk := cache.getChunk(chunkIdx)
	if inChunk >= len(chunk) {
		return ""
	}
	availInChunk := min(readLen, len(chunk)-inChunk)
	fast := chunk[inChunk : inChunk+availInChunk]
	if before, _, ok := bytes.Cut(fast, []byte{0}); ok {
		return validateASCIIString(before)
	}
	if availInChunk == readLen || len(chunk) < peChunkSize {
		return validateASCIIString(fast)
	}

	var buf [256]byte
	n := copy(buf[:], fast)
	n += cache.readAt(buf[n:readLen], off+int64(n))
	slice := buf[:n]
	if before, _, ok := bytes.Cut(slice, []byte{0}); ok {
		slice = before
	}
	return validateASCIIString(slice)
}

func validateASCIIString(slice []byte) string {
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
	return orderedSet(found, apiOrder)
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
