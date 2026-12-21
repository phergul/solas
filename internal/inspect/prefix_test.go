package inspect

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildPEWithFileVersion(major, minor, build, rev uint16) []byte {
	const (
		peOffset   = 0x80
		optSize    = 0xF0 // PE32+
		secOff     = peOffset + 24 + optSize
		rsrcRawOff = 0x400
		rsrcRawSz  = 0x200
	)
	buf := make([]byte, rsrcRawOff+rsrcRawSz)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3C:], peOffset)

	// PE\0\0 + COFF header (x64, 1 section)
	copy(buf[peOffset:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(buf[peOffset+4:], 0x8664)
	binary.LittleEndian.PutUint16(buf[peOffset+6:], 1)
	binary.LittleEndian.PutUint16(buf[peOffset+20:], optSize)
	binary.LittleEndian.PutUint16(buf[peOffset+22:], 0x2022)

	// Optional header PE32+ (16 data directories = 0xF0 bytes)
	binary.LittleEndian.PutUint16(buf[peOffset+24:], 0x020B)
	binary.LittleEndian.PutUint32(buf[peOffset+24+108:], 16)

	// .rsrc section header
	copy(buf[secOff:], ".rsrc")
	binary.LittleEndian.PutUint32(buf[secOff+8:], rsrcRawSz)  // VirtualSize
	binary.LittleEndian.PutUint32(buf[secOff+12:], 0x1000)    // VirtualAddress
	binary.LittleEndian.PutUint32(buf[secOff+16:], rsrcRawSz) // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[secOff+20:], rsrcRawOff)

	// VS_FIXEDFILEINFO inside .rsrc
	voff := rsrcRawOff + 0x40
	binary.LittleEndian.PutUint32(buf[voff:], vsFixedFileInfoMagic)
	binary.LittleEndian.PutUint32(buf[voff+4:], vsFixedFileInfoVer1)
	binary.LittleEndian.PutUint32(buf[voff+8:], uint32(major)<<16|uint32(minor))
	binary.LittleEndian.PutUint32(buf[voff+12:], uint32(build)<<16|uint32(rev))
	return buf
}

func TestInspectPrefixVCRuntime(t *testing.T) {
	t.Run("outdated x64 msvcp140", func(t *testing.T) {
		pfx := t.TempDir()
		dllPath := filepath.Join(pfx, "drive_c", "windows", "system32", "msvcp140.dll")
		if err := os.MkdirAll(filepath.Dir(dllPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dllPath, buildPEWithFileVersion(14, 28, 29334, 0), 0o644); err != nil {
			t.Fatal(err)
		}
		ver, outdated := InspectPrefixVCRuntime(pfx, ArchX64)
		if ver != "14.28.29334.0" || !outdated {
			t.Fatalf("InspectPrefixVCRuntime = (%q, %v), want (\"14.28.29334.0\", true)", ver, outdated)
		}
	})

	t.Run("current x64 msvcp140 14.40+", func(t *testing.T) {
		for _, tc := range []struct {
			maj, min, bld, rev uint16
			want               string
		}{
			{14, 40, 33807, 0, "14.40.33807.0"},
			{14, 51, 36247, 0, "14.51.36247.0"},
		} {
			pfx := t.TempDir()
			dllPath := filepath.Join(pfx, "drive_c", "windows", "system32", "msvcp140.dll")
			if err := os.MkdirAll(filepath.Dir(dllPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dllPath, buildPEWithFileVersion(tc.maj, tc.min, tc.bld, tc.rev), 0o644); err != nil {
				t.Fatal(err)
			}
			ver, outdated := InspectPrefixVCRuntime(pfx, ArchX64)
			if ver != tc.want || outdated {
				t.Fatalf("InspectPrefixVCRuntime(%s) = (%q, %v), want (%q, false)", tc.want, ver, outdated, tc.want)
			}
		}
	})

	t.Run("x86 checks syswow64", func(t *testing.T) {
		pfx := t.TempDir()
		dllPath := filepath.Join(pfx, "drive_c", "windows", "syswow64", "msvcp140.dll")
		if err := os.MkdirAll(filepath.Dir(dllPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dllPath, buildPEWithFileVersion(14, 29, 30133, 0), 0o644); err != nil {
			t.Fatal(err)
		}
		ver, outdated := InspectPrefixVCRuntime(pfx, ArchX86)
		if ver != "14.29.30133.0" || !outdated {
			t.Fatalf("InspectPrefixVCRuntime(x86) = (%q, %v), want (\"14.29.30133.0\", true)", ver, outdated)
		}
	})

	t.Run("missing prefix or non-PE file returns false", func(t *testing.T) {
		if ver, outdated := InspectPrefixVCRuntime("", ArchX64); ver != "" || outdated {
			t.Fatalf("empty prefix = (%q, %v), want (\"\", false)", ver, outdated)
		}
		pfx := t.TempDir()
		if ver, outdated := InspectPrefixVCRuntime(pfx, ArchX64); ver != "" || outdated {
			t.Fatalf("missing dll = (%q, %v), want (\"\", false)", ver, outdated)
		}
		dllPath := filepath.Join(pfx, "drive_c", "windows", "system32", "msvcp140.dll")
		if err := os.MkdirAll(filepath.Dir(dllPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dllPath, []byte("not-a-pe"), 0o644); err != nil {
			t.Fatal(err)
		}
		if ver, outdated := InspectPrefixVCRuntime(pfx, ArchX64); ver != "" || outdated {
			t.Fatalf("invalid PE = (%q, %v), want (\"\", false)", ver, outdated)
		}
	})
}
