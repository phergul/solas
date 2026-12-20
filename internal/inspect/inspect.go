package inspect

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"
)

const maxWalkDepth = 6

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
	return AnalyzeContext(context.Background(), installDir)
}

// AnalyzeContext inspects a game installation directory without modifying any files,
// stopping early if ctx is cancelled.
func AnalyzeContext(ctx context.Context, installDir string) (Analysis, error) {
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
			detectEngineDir(slashRel, lowerName, &signals)

			if depth > maxWalkDepth {
				return filepath.SkipDir
			}
			if skippedDirs[lowerName] {
				if lowerName == "support" || lowerName == "redist" {
					scanDirForAntiCheat(ctx, path, maxWalkDepth-depth, signals.antiCheat)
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
			peInfo, size, peErr := inspectPEWithSize(path)
			if peErr != nil {
				return nil
			}
			candidates = append(candidates, exeCandidate{
				path:    path,
				relPath: slashRel,
				lower:   lowerName,
				size:    size,
				depth:   depth,
				arch:    peInfo.Arch,
				apis:    DetectAPIsFromImports(peInfo.ImportedDLLs),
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
		Upscalers:     orderedSet(signals.upscalers, upscalerOrder),
		HasStreamline: signals.hasStreamline,
		AntiCheat:     orderedSet(signals.antiCheat, antiCheatOrder),
	}

	for dir, files := range modFilesByDir {
		slices.Sort(files)
		modFilesByDir[dir] = files
	}

	if resolved := resolveExecutableCandidates(candidates, signals, cleanRoot, unityPlayerPaths, modFilesByDir); len(resolved) > 0 {
		result.Candidates = resolved
		result = result.withCandidate(resolved[0])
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
			analysis, err := AnalyzeContext(gctx, dir)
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

func orderedSet[T comparable](m map[T]bool, order []T) []T {
	var res []T
	for _, item := range order {
		if m[item] {
			res = append(res, item)
		}
	}
	return res
}
