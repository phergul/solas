package inspect

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

const maxExecutableCandidates = 16

type exeCandidate struct {
	path    string
	relPath string
	lower   string
	size    int64
	depth   int
	arch    Arch
	apis    []GraphicsAPI
	score   int
}

var (
	exePenaltyTokens = []string{
		"launcher", "prelauncher", "updater", "config", "settings",
		"benchmark", "dedicated", "editor",
		"protected_game", "anticheat", "battleye",
	}
	exeWordPenaltyTokens = []string{
		"server", "tool", "eac", "be",
	}
	ignoredHelperExes = map[string]bool{
		"unitycrashhandler64.exe":     true,
		"unitycrashhandler32.exe":     true,
		"crashreportclient.exe":       true,
		"unrealcefsubprocess.exe":     true,
		"ue4prereqsetup_x64.exe":      true,
		"ueprereqsetup_x64.exe":       true,
		"dxsetup.exe":                 true,
		"easyanticheat_eos_setup.exe": true,
		"easyanticheat_setup.exe":     true,
		"beservice.exe":               true,
		"beservice_x64.exe":           true,
		"zfgamebrowser.exe":           true,
		"crashpad_handler.exe":        true,
		"bs_crashreporter.exe":        true,
		"crs-handler.exe":             true,
		"crs-uploader.exe":            true,
		"cleanup.exe":                 true,
		"touchup.exe":                 true,
		"activationui.exe":            true,
		"ealink.exe":                  true,
		"ubisoftconnectinstaller.exe": true,
		"epicwebhelper.exe":           true,
	}
	ignoredHelperPrefixes = []string{
		"unins",
		"vcredist",
		"vc_redist",
		"dotnet",
		"ndp4",
		"directx",
		"installscript",
		"crashreport",
		"crashhandler",
	}
)

func resolveExecutableCandidates(
	candidates []exeCandidate,
	signals scanSignals,
	cleanRoot string,
	unityPlayerPaths map[string]string,
	modFilesByDir map[string][]string,
) []ExecutableCandidate {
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
		apis := maps.Clone(signals.apiHints)
		if apis == nil {
			apis = make(map[GraphicsAPI]bool, len(c.apis))
		}
		for _, api := range c.apis {
			apis[api] = true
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
			GraphicsAPIs:     orderedSet(apis, apiOrder),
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
			GraphicsAPIs:     orderedSet(signals.apiHints, apiOrder),
			ExistingModFiles: slices.Clone(modFilesByDir[targetDir]),
		}
	}

	if len(candidates) == 0 {
		if signals.elfCandidate != "" {
			return []ExecutableCandidate{buildELFCandidate()}
		}
		return nil
	}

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

	useELF := preferELFCandidate(candidates[0], signals, cleanRoot)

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
	return resolved
}

func preferELFCandidate(best exeCandidate, signals scanSignals, cleanRoot string) bool {
	if signals.elfCandidate == "" {
		return false
	}
	if best.score < 0 {
		return true
	}
	if best.depth > 1 && strings.Count(signals.elfRelPath, "/") == 0 && cleanRoot != "" {
		elfStem := cleanAlphaNum(strings.ToLower(strings.TrimSuffix(filepath.Base(signals.elfCandidate), filepath.Ext(signals.elfCandidate))))
		peStem := cleanAlphaNum(strings.TrimSuffix(best.lower, ".exe"))
		elfMatches := elfStem != "" && (strings.Contains(cleanRoot, elfStem) || strings.Contains(elfStem, cleanRoot))
		peMatches := peStem != "" && (strings.Contains(cleanRoot, peStem) || strings.Contains(peStem, cleanRoot))
		if elfMatches && !peMatches {
			return true
		}
	}
	return false
}

func scoreExeCandidate(c exeCandidate, cleanRoot string, hasUnitySibling bool) int {
	score := 0
	lowerRel := strings.ToLower(c.relPath)

	// Strong Unreal Engine shipping executable bonus (actual binary vs root bootstrapper).
	if strings.HasSuffix(c.lower, "-win64-shipping.exe") || strings.HasSuffix(c.lower, "-wingdk-shipping.exe") {
		score += 120
	}
	if strings.Contains(lowerRel, "/binaries/win64/") {
		score += 60
	} else if strings.Contains(lowerRel, "/bin/x64/") || strings.Contains(lowerRel, "/x64/") {
		score += 25
	}

	// Unity games have a small executable right next to UnityPlayer.dll.
	if hasUnitySibling {
		score += 70
	}

	// Prefer 64-bit binaries over 32-bit when both are shipped.
	switch c.arch {
	case ArchX64:
		score += 20
	case ArchX86:
		score += 5
	}

	// Bonus when executable name resembles the game install folder.
	exeStem := strings.TrimSuffix(c.lower, ".exe")
	cleanStem := cleanAlphaNum(exeStem)
	if cleanStem != "" && cleanRoot != "" && (strings.Contains(cleanRoot, cleanStem) || strings.Contains(cleanStem, cleanRoot)) {
		score += 25
	}

	// Larger executables are generally the real game binary rather than a stub launcher.
	switch {
	case c.size >= 20*1024*1024:
		score += 40
	case c.size >= 5*1024*1024:
		score += 25
	case c.size >= 1*1024*1024:
		score += 10
	}

	// Slight preference for shallower depth when everything else is equal.
	if c.depth == 1 {
		score += 10
	} else if c.depth > 3 && !strings.Contains(lowerRel, "/binaries/") {
		score -= (c.depth - 3) * 10
	}

	// Penalize launchers, tools, anti-cheat wrappers, servers, benchmarks.
	for _, token := range exePenaltyTokens {
		if strings.Contains(c.lower, token) {
			score -= 80
		}
	}
	words := splitExeWords(strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path)))
	for _, token := range exeWordPenaltyTokens {
		if token == "be" {
			if strings.HasSuffix(exeStem, "_be") || strings.HasSuffix(exeStem, "-be") {
				score -= 80
			}
			continue
		}
		if slices.Contains(words, token) {
			score -= 80
		}
	}

	return score
}

func splitExeWords(stem string) []string {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	for i := range len(stem) {
		ch := stem[i]
		isUpper := ch >= 'A' && ch <= 'Z'
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		if !isUpper && !isLower && !isDigit {
			flush()
			continue
		}
		if i > 0 && cur.Len() > 0 && isUpper {
			prev := stem[i-1]
			prevLower := prev >= 'a' && prev <= 'z'
			prevDigit := prev >= '0' && prev <= '9'
			nextLower := i+1 < len(stem) && stem[i+1] >= 'a' && stem[i+1] <= 'z'
			prevUpper := prev >= 'A' && prev <= 'Z'
			if prevLower || prevDigit || (prevUpper && nextLower) {
				flush()
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return words
}

func isIgnoredHelperExe(lowerName string) bool {
	if ignoredHelperExes[lowerName] {
		return true
	}
	for _, p := range ignoredHelperPrefixes {
		if strings.HasPrefix(lowerName, p) {
			return true
		}
	}
	return false
}

func isPotentialELFFilename(lowerName string) bool {
	if strings.Contains(lowerName, ".so.") || strings.HasSuffix(lowerName, ".so") {
		return false
	}
	ext := filepath.Ext(lowerName)
	switch ext {
	case "", ".x86_64", ".x86", ".bin", ".linux":
		return true
	default:
		return false
	}
}

func cleanAlphaNum(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		}
	}
	return b.String()
}
