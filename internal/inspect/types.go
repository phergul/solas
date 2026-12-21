package inspect

import (
	"path/filepath"
	"slices"
	"strings"
)

// Arch identifies the CPU architecture of a game binary.
type Arch string

const (
	ArchX64     Arch = "x64"
	ArchX86     Arch = "x86"
	ArchARM64   Arch = "ARM64"
	ArchUnknown Arch = "Unknown"
)

// GraphicsAPI identifies a rendering API used by a game.
type GraphicsAPI string

const (
	APIDX12   GraphicsAPI = "DX12"
	APIDX11   GraphicsAPI = "DX11"
	APIDX10   GraphicsAPI = "DX10"
	APIDX9    GraphicsAPI = "DX9"
	APIVulkan GraphicsAPI = "Vulkan"
	APIOpenGL GraphicsAPI = "OpenGL"
)

// Engine identifies the detected game engine.
type Engine string

const (
	EngineUnreal    Engine = "Unreal Engine"
	EngineUnity     Engine = "Unity"
	EngineGodot     Engine = "Godot"
	EngineRE        Engine = "RE Engine"
	EngineRED       Engine = "REDengine"
	EngineCreation  Engine = "Creation Engine"
	EngineSource2   Engine = "Source 2"
	EngineSource    Engine = "Source"
	EngineFrostbite Engine = "Frostbite"
	EngineUnknown   Engine = "Unknown"
)

// Upscaler identifies an upscaling or frame-generation SDK bundled with a game.
type Upscaler string

const (
	UpscalerDLSS  Upscaler = "DLSS"
	UpscalerDLSSG Upscaler = "DLSS-G"
	UpscalerDLSSD Upscaler = "DLSS-D"
	UpscalerFSR31 Upscaler = "FSR 3.1+"
	UpscalerFSR3  Upscaler = "FSR 3.0"
	UpscalerFSR2  Upscaler = "FSR 2"
	UpscalerXeSS  Upscaler = "XeSS"
)

// AntiCheat identifies an anti-cheat system detected in a game directory.
type AntiCheat string

const (
	AntiCheatEAC      AntiCheat = "EasyAntiCheat"
	AntiCheatBattlEye AntiCheat = "BattlEye"
)

// ExecutableCandidate describes a discovered executable binary inside a game directory.
type ExecutableCandidate struct {
	Path             string
	RelPath          string
	TargetDir        string
	Arch             Arch
	IsNativeLinux    bool
	GraphicsAPIs     []GraphicsAPI
	ExistingModFiles []string
	Score            int
}

// Analysis holds read-only binary, engine, upscaler, anti-cheat, and prefix runtime inspection results.
type Analysis struct {
	InstallDir       string
	PrimaryExe       string
	PrimaryRelExe    string
	TargetDir        string
	Arch             Arch
	IsNativeLinux    bool
	GraphicsAPIs     []GraphicsAPI
	Engine           Engine
	Upscalers        []Upscaler
	HasStreamline    bool
	AntiCheat        []AntiCheat
	ExistingModFiles []string
	Candidates       []ExecutableCandidate
	MSVCP140Version  string
	OutdatedMSVCP140 bool
}

// ResolveTarget returns a copy of a with its active executable fields updated to match
// targetRelExe from a.Candidates. When targetRelExe is empty, it selects the automatic
// primary candidate (Candidates[0]). The returned bool is true when targetRelExe is empty
// or matched a candidate, and false when a non-empty targetRelExe was not found (falling
// back to Candidates[0]).
func (a Analysis) ResolveTarget(targetRelExe string) (Analysis, bool) {
	want := normalizeCandidateRelPath(targetRelExe)
	if len(a.Candidates) == 0 {
		return a, want == ""
	}
	if want == "" {
		return a.withCandidate(a.Candidates[0]), true
	}
	for _, c := range a.Candidates {
		if c.RelPath == want {
			return a.withCandidate(c), true
		}
	}
	for _, c := range a.Candidates {
		if strings.EqualFold(c.RelPath, want) {
			return a.withCandidate(c), true
		}
	}
	return a.withCandidate(a.Candidates[0]), false
}

func (a Analysis) withCandidate(c ExecutableCandidate) Analysis {
	out := a
	out.PrimaryExe = c.Path
	out.PrimaryRelExe = c.RelPath
	out.TargetDir = c.TargetDir
	out.Arch = c.Arch
	out.IsNativeLinux = c.IsNativeLinux
	out.GraphicsAPIs = slices.Clone(c.GraphicsAPIs)
	out.ExistingModFiles = slices.Clone(c.ExistingModFiles)
	return out
}

func normalizeCandidateRelPath(rel string) string {
	s := strings.TrimSpace(filepath.ToSlash(rel))
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	return s
}

// HasAntiCheat reports whether any anti-cheat middleware was detected.
func (a Analysis) HasAntiCheat() bool {
	return len(a.AntiCheat) > 0
}

// IsDLSSOnly reports whether the game ships DLSS without native FSR 2/3/3.1 or XeSS libraries.
func (a Analysis) IsDLSSOnly() bool {
	if !slices.Contains(a.Upscalers, UpscalerDLSS) {
		return false
	}
	for _, u := range a.Upscalers {
		switch u {
		case UpscalerFSR2, UpscalerFSR3, UpscalerFSR31, UpscalerXeSS:
			return false
		}
	}
	return true
}
