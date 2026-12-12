package inspect

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"golang.org/x/sync/errgroup"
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

// Analysis holds read-only binary, engine, upscaler, and anti-cheat inspection results.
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
}

// HasAntiCheat reports whether any anti-cheat middleware was detected.
func (a Analysis) HasAntiCheat() bool {
	return len(a.AntiCheat) > 0
}

const maxWalkDepth = 6

var skippedDirs = map[string]bool{
	"_commonredist": true,
	"redist":        true,
	"__installer":   true,
	"directx":       true,
	"support":       true,
	"vcredist":      true,
	".git":          true,
}

type scanSignals struct {
	hasUEWin64Shipping bool
	hasUEEngineDir     bool
	hasUEPrereq        bool
	hasUEPak           bool
	hasUnityPlayer     bool
	hasUnityData       bool
	hasGodotPck        bool
	hasREChunk         bool
	hasREDMarker       bool
	hasCreationESM     bool
	hasSource2DLL      bool
	hasSourceTier0     bool
	hasFrostbiteTOC    bool
	hasStreamline      bool

	unityPlayerPath string
	apiHints        map[GraphicsAPI]bool
	upscalers       map[Upscaler]bool
	antiCheat       map[AntiCheat]bool
	elfCandidate    string
	elfRelPath      string
	elfSize         int64
}

// Analyze inspects a game installation directory without modifying any files.
func Analyze(installDir string) (Analysis, error) {
	info, err := os.Stat(installDir)
	if err != nil {
		return Analysis{}, err
	}
	if !info.IsDir() {
		return Analysis{}, os.ErrInvalid
	}

	absRoot := filepath.Clean(installDir)
	rootBaseLower := strings.ToLower(filepath.Base(absRoot))

	signals := scanSignals{
		apiHints:  make(map[GraphicsAPI]bool),
		upscalers: make(map[Upscaler]bool),
		antiCheat: make(map[AntiCheat]bool),
	}

	var (
		candidates []exeCandidate
		dirHasFile = make(map[string]map[string]bool)
	)

	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == absRoot {
			return nil
		}

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		lowerRel := strings.ToLower(slashRel)
		lowerName := strings.ToLower(d.Name())
		depth := strings.Count(slashRel, "/") + 1

		if d.IsDir() {
			detectAntiCheatDir(lowerName, signals.antiCheat)
			detectEngineDir(lowerRel, lowerName, &signals)

			if depth > maxWalkDepth || skippedDirs[lowerName] {
				return filepath.SkipDir
			}
			return nil
		}

		// Record sibling files for UnityPlayer.dll / context lookups.
		parentDir := filepath.Dir(path)
		if dirHasFile[parentDir] == nil {
			dirHasFile[parentDir] = make(map[string]bool)
		}
		dirHasFile[parentDir][lowerName] = true

		detectAntiCheatFile(lowerName, signals.antiCheat)
		detectUpscalerFile(lowerName, &signals)
		detectEngineFile(lowerRel, lowerName, path, &signals)
		detectAPIHintFile(lowerName, signals.apiHints)

		if strings.HasSuffix(lowerName, ".exe") {
			if isIgnoredHelperExe(lowerName) {
				return nil
			}
			peInfo, peErr := InspectPE(path)
			if peErr != nil {
				return nil
			}
			var size int64
			if fi, statErr := d.Info(); statErr == nil {
				size = fi.Size()
			}
			candidates = append(candidates, exeCandidate{
				path:    path,
				relPath: slashRel,
				lower:   lowerName,
				size:    size,
				depth:   depth,
				pe:      peInfo,
			})
			return nil
		}

		// Track potential native Linux ELF binaries if no .exe is found.
		if depth <= 4 && isPotentialELFFilename(lowerName) {
			if fi, statErr := d.Info(); statErr == nil && fi.Mode().Perm()&0o111 != 0 && fi.Size() > signals.elfSize {
				if isELFFile(path) {
					signals.elfCandidate = path
					signals.elfRelPath = slashRel
					signals.elfSize = fi.Size()
				}
			}
		}

		return nil
	})
	if walkErr != nil {
		return Analysis{}, walkErr
	}

	result := Analysis{
		InstallDir:    absRoot,
		TargetDir:     absRoot,
		Arch:          ArchUnknown,
		Engine:        resolveEngine(signals),
		Upscalers:     orderedUpscalers(signals.upscalers),
		HasStreamline: signals.hasStreamline,
		AntiCheat:     orderedAntiCheat(signals.antiCheat),
	}

	if len(candidates) > 0 {
		for i := range candidates {
			candidates[i].score = scoreExeCandidate(candidates[i], rootBaseLower, dirHasFile[filepath.Dir(candidates[i].path)])
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			if candidates[i].size != candidates[j].size {
				return candidates[i].size > candidates[j].size
			}
			return candidates[i].relPath < candidates[j].relPath
		})

		best := candidates[0]
		result.PrimaryExe = best.path
		result.PrimaryRelExe = best.relPath
		result.TargetDir = filepath.Dir(best.path)
		result.Arch = best.pe.Arch

		apis := make(map[GraphicsAPI]bool, len(signals.apiHints))
		for api := range signals.apiHints {
			apis[api] = true
		}
		for _, api := range DetectAPIsFromImports(best.pe.ImportedDLLs) {
			apis[api] = true
		}

		// Unity games link graphics APIs through UnityPlayer.dll rather than the tiny stub exe.
		if signals.unityPlayerPath != "" {
			if upInfo, err := InspectPE(signals.unityPlayerPath); err == nil {
				for _, api := range DetectAPIsFromImports(upInfo.ImportedDLLs) {
					apis[api] = true
				}
			}
		}

		result.GraphicsAPIs = orderedAPIs(apis)
	} else if signals.elfCandidate != "" {
		result.PrimaryExe = signals.elfCandidate
		result.PrimaryRelExe = signals.elfRelPath
		result.TargetDir = filepath.Dir(signals.elfCandidate)
		result.IsNativeLinux = true
		result.GraphicsAPIs = orderedAPIs(signals.apiHints)
	}

	result.ExistingModFiles = detectExistingModFiles(result.TargetDir)

	return result, nil
}

// AnalyzeAll inspects each directory in dirs concurrently with bounded parallelism,
// returning results in the same index order as dirs.
func AnalyzeAll(ctx context.Context, dirs []string) []Analysis {
	results := make([]Analysis, len(dirs))
	if len(dirs) == 0 {
		return results
	}

	limit := runtime.NumCPU()
	if limit < 2 {
		limit = 2
	}
	if limit > 8 {
		limit = 8
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(limit)

	for i, dir := range dirs {
		i, dir := i, dir
		g.Go(func() error {
			if gctx.Err() != nil {
				return nil
			}
			analysis, err := Analyze(dir)
			if err != nil {
				results[i] = Analysis{
					InstallDir: dir,
					TargetDir:  dir,
					Arch:       ArchUnknown,
					Engine:     EngineUnknown,
				}
				return nil
			}
			results[i] = analysis
			return nil
		})
	}

	_ = g.Wait()
	return results
}

func orderedAPIs(m map[GraphicsAPI]bool) []GraphicsAPI {
	order := []GraphicsAPI{APIDX12, APIDX11, APIDX10, APIDX9, APIVulkan, APIOpenGL}
	var res []GraphicsAPI
	for _, api := range order {
		if m[api] {
			res = append(res, api)
		}
	}
	return res
}

func orderedUpscalers(m map[Upscaler]bool) []Upscaler {
	order := []Upscaler{UpscalerDLSS, UpscalerDLSSG, UpscalerDLSSD, UpscalerFSR31, UpscalerFSR3, UpscalerFSR2, UpscalerXeSS}
	var res []Upscaler
	for _, u := range order {
		if m[u] {
			res = append(res, u)
		}
	}
	return res
}

func orderedAntiCheat(m map[AntiCheat]bool) []AntiCheat {
	order := []AntiCheat{AntiCheatEAC, AntiCheatBattlEye}
	var res []AntiCheat
	for _, ac := range order {
		if m[ac] {
			res = append(res, ac)
		}
	}
	return res
}
