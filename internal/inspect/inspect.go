package inspect

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	Candidates       []ExecutableCandidate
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

const (
	maxWalkDepth            = 6
	maxExecutableCandidates = 16
)

var (
	skippedDirs = map[string]bool{
		"_commonredist": true,
		"redist":        true,
		"__installer":   true,
		"directx":       true,
		"support":       true,
		"vcredist":      true,
		".git":          true,
	}
	apiOrder       = []GraphicsAPI{APIDX12, APIDX11, APIDX10, APIDX9, APIVulkan, APIOpenGL}
	upscalerOrder  = []Upscaler{UpscalerDLSS, UpscalerDLSSG, UpscalerDLSSD, UpscalerFSR31, UpscalerFSR3, UpscalerFSR2, UpscalerXeSS}
	antiCheatOrder = []AntiCheat{AntiCheatEAC, AntiCheatBattlEye}
)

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
	return analyzeContext(context.Background(), installDir)
}

func analyzeContext(ctx context.Context, installDir string) (Analysis, error) {
	info, err := os.Stat(installDir)
	if err != nil {
		return Analysis{}, err
	}
	if !info.IsDir() {
		return Analysis{}, os.ErrInvalid
	}

	absRoot := filepath.Clean(installDir)
	absRootPrefix := absRoot
	if !strings.HasSuffix(absRootPrefix, string(filepath.Separator)) {
		absRootPrefix += string(filepath.Separator)
	}
	cleanRoot := cleanAlphaNum(strings.ToLower(filepath.Base(absRoot)))

	signals := scanSignals{
		apiHints:  make(map[GraphicsAPI]bool),
		upscalers: make(map[Upscaler]bool),
		antiCheat: make(map[AntiCheat]bool),
	}

	var (
		candidates       []exeCandidate
		unityPlayerPaths map[string]string
		modFilesByDir    map[string][]string
	)

	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if path == absRoot {
			return nil
		}

		var rel string
		if strings.HasPrefix(path, absRootPrefix) {
			rel = path[len(absRootPrefix):]
		} else {
			var relErr error
			rel, relErr = filepath.Rel(absRoot, path)
			if relErr != nil {
				return nil
			}
		}
		slashRel := filepath.ToSlash(rel)
		name := d.Name()
		lowerName := strings.ToLower(name)
		depth := strings.Count(slashRel, "/") + 1

		if d.IsDir() {
			detectAntiCheatDir(lowerName, signals.antiCheat)
			detectEngineDir(strings.ToLower(slashRel), lowerName, &signals)

			if depth > maxWalkDepth {
				return filepath.SkipDir
			}
			if skippedDirs[lowerName] {
				if lowerName == "support" || lowerName == "redist" {
					scanDirForAntiCheat(path, maxWalkDepth-depth, signals.antiCheat)
				}
				return filepath.SkipDir
			}
			return nil
		}

		if lowerName == "unityplayer.dll" {
			if unityPlayerPaths == nil {
				unityPlayerPaths = make(map[string]string, 1)
			}
			unityPlayerPaths[filepath.Dir(path)] = path
		}

		if isExistingModFilename(lowerName) {
			if modFilesByDir == nil {
				modFilesByDir = make(map[string][]string)
			}
			parentDir := filepath.Dir(path)
			modFilesByDir[parentDir] = append(modFilesByDir[parentDir], name)
		}

		detectAntiCheatFile(lowerName, signals.antiCheat)
		detectUpscalerFile(lowerName, &signals)
		detectEngineFile(slashRel, lowerName, path, &signals)
		detectAPIHintFile(lowerName, signals.apiHints)

		if strings.HasSuffix(lowerName, ".exe") {
			if isIgnoredHelperExe(lowerName) {
				return nil
			}
			arch, peErr := inspectPEArch(path)
			if peErr != nil {
				return nil
			}
			var size int64
			if fi, statErr := os.Stat(path); statErr == nil && !fi.IsDir() {
				size = fi.Size()
			}
			candidates = append(candidates, exeCandidate{
				path:    path,
				relPath: slashRel,
				lower:   lowerName,
				size:    size,
				depth:   depth,
				arch:    arch,
			})
			return nil
		}

		// Always check for native Linux ELF binaries so a stray Windows helper .exe
		// in a native Linux game does not disable ELF inspection.
		if depth <= 4 && isPotentialELFFilename(lowerName) {
			if fi, statErr := os.Stat(path); statErr == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 && fi.Size() > signals.elfSize {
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

	for dir, files := range modFilesByDir {
		slices.Sort(files)
		modFilesByDir[dir] = files
	}

	unityAPICache := make(map[string][]GraphicsAPI)
	resolveUnityAPIs := func(unityPath string) []GraphicsAPI {
		if unityPath == "" {
			return nil
		}
		if cached, ok := unityAPICache[unityPath]; ok {
			return cached
		}
		var apis []GraphicsAPI
		if upInfo, err := InspectPE(unityPath); err == nil {
			apis = DetectAPIsFromImports(upInfo.ImportedDLLs)
		}
		unityAPICache[unityPath] = apis
		return apis
	}

	buildPECandidate := func(c exeCandidate) ExecutableCandidate {
		targetDir := filepath.Dir(c.path)
		apis := make(map[GraphicsAPI]bool, len(signals.apiHints))
		for api := range signals.apiHints {
			apis[api] = true
		}
		if peInfo, peErr := InspectPE(c.path); peErr == nil {
			for _, api := range DetectAPIsFromImports(peInfo.ImportedDLLs) {
				apis[api] = true
			}
		}

		// Unity games link graphics APIs through UnityPlayer.dll rather than the tiny stub exe.
		// Prefer UnityPlayer.dll located directly inside targetDir.
		unityPath := unityPlayerPaths[targetDir]
		if unityPath == "" {
			unityPath = signals.unityPlayerPath
		}
		for _, api := range resolveUnityAPIs(unityPath) {
			apis[api] = true
		}

		return ExecutableCandidate{
			Path:             c.path,
			RelPath:          c.relPath,
			TargetDir:        targetDir,
			Arch:             c.arch,
			GraphicsAPIs:     orderedAPIs(apis),
			ExistingModFiles: slices.Clone(modFilesByDir[targetDir]),
			Score:            c.score,
		}
	}

	buildELFCandidate := func() ExecutableCandidate {
		targetDir := filepath.Dir(signals.elfCandidate)
		return ExecutableCandidate{
			Path:             signals.elfCandidate,
			RelPath:          signals.elfRelPath,
			TargetDir:        targetDir,
			Arch:             ArchUnknown,
			IsNativeLinux:    true,
			GraphicsAPIs:     orderedAPIs(signals.apiHints),
			ExistingModFiles: slices.Clone(modFilesByDir[targetDir]),
		}
	}

	if len(candidates) > 0 {
		for i := range candidates {
			_, hasUnitySibling := unityPlayerPaths[filepath.Dir(candidates[i].path)]
			candidates[i].score = scoreExeCandidate(candidates[i], cleanRoot, hasUnitySibling)
		}
		slices.SortFunc(candidates, func(a, b exeCandidate) int {
			if c := cmp.Compare(b.score, a.score); c != 0 {
				return c
			}
			if c := cmp.Compare(b.size, a.size); c != 0 {
				return c
			}
			return cmp.Compare(a.relPath, b.relPath)
		})

		best := candidates[0]
		useELF := false
		if signals.elfCandidate != "" {
			if best.score < 0 {
				useELF = true
			} else if best.depth > 1 && strings.Count(signals.elfRelPath, "/") == 0 && cleanRoot != "" {
				elfStem := cleanAlphaNum(strings.ToLower(strings.TrimSuffix(filepath.Base(signals.elfCandidate), filepath.Ext(signals.elfCandidate))))
				peStem := cleanAlphaNum(strings.TrimSuffix(best.lower, ".exe"))
				elfMatches := elfStem != "" && (strings.Contains(cleanRoot, elfStem) || strings.Contains(elfStem, cleanRoot))
				peMatches := peStem != "" && (strings.Contains(cleanRoot, peStem) || strings.Contains(peStem, cleanRoot))
				if elfMatches && !peMatches {
					useELF = true
				}
			}
		}

		peLimit := maxExecutableCandidates
		if signals.elfCandidate != "" {
			peLimit = maxExecutableCandidates - 1
		}
		if len(candidates) > peLimit {
			candidates = candidates[:peLimit]
		}

		resolved := make([]ExecutableCandidate, 0, len(candidates)+1)
		if useELF {
			resolved = append(resolved, buildELFCandidate())
		}
		for _, c := range candidates {
			resolved = append(resolved, buildPECandidate(c))
		}
		if !useELF && signals.elfCandidate != "" {
			resolved = append(resolved, buildELFCandidate())
		}
		result.Candidates = resolved
		result = result.withCandidate(resolved[0])
	} else if signals.elfCandidate != "" {
		elfCand := buildELFCandidate()
		result.Candidates = []ExecutableCandidate{elfCand}
		result = result.withCandidate(elfCand)
	} else if found := modFilesByDir[result.TargetDir]; len(found) > 0 {
		result.ExistingModFiles = slices.Clone(found)
	}

	return result, nil
}

// AnalyzeAll inspects each directory in dirs concurrently with bounded parallelism,
// returning results in the same index order as dirs.
func AnalyzeAll(ctx context.Context, dirs []string) []Analysis {
	results := make([]Analysis, len(dirs))
	if len(dirs) == 0 {
		return results
	}

	limit := min(max(runtime.NumCPU(), 2), 8)

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(limit)

	for i, dir := range dirs {
		g.Go(func() error {
			if gctx.Err() != nil {
				results[i] = Analysis{
					InstallDir: dir,
					TargetDir:  dir,
					Arch:       ArchUnknown,
					Engine:     EngineUnknown,
				}
				return nil
			}
			analysis, err := analyzeContext(gctx, dir)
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
	var res []GraphicsAPI
	for _, api := range apiOrder {
		if m[api] {
			res = append(res, api)
		}
	}
	return res
}

func orderedUpscalers(m map[Upscaler]bool) []Upscaler {
	var res []Upscaler
	for _, u := range upscalerOrder {
		if m[u] {
			res = append(res, u)
		}
	}
	return res
}

func orderedAntiCheat(m map[AntiCheat]bool) []AntiCheat {
	var res []AntiCheat
	for _, ac := range antiCheatOrder {
		if m[ac] {
			res = append(res, ac)
		}
	}
	return res
}
