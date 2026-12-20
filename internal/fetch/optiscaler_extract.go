package fetch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/safeio"
)

// ExtractOptiScalerBundle extracts OptiScaler.dll, bundled companion backend DLLs, the default
// OptiScaler.ini template, and optional bundled fakenvapi files from a .7z or .zip archive into bundleDir.
func ExtractOptiScalerBundle(archivePath string, arch inspect.Arch, bundleDir string) (OptiScalerBundle, error) {
	return extractOptiScalerBundleContext(context.Background(), archivePath, arch, bundleDir)
}

func extractOptiScalerBundleContext(ctx context.Context, archivePath string, arch inspect.Arch, bundleDir string) (OptiScalerBundle, error) {
	if arch == "" || arch == inspect.ArchUnknown {
		arch = inspect.ArchX64
	}

	entries, closer, err := openArchiveEntries("OptiScaler", archivePath)
	if err != nil {
		return OptiScalerBundle{}, err
	}
	defer closer.Close()

	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		return OptiScalerBundle{}, fmt.Errorf("create bundle directory %s: %w", bundleDir, err)
	}

	var (
		mainEntries     []archiveEntry
		mainFallbacks   []archiveEntry
		iniEntry        *archiveEntry
		iniFallback     *archiveEntry
		fakeNVAPIList   []archiveEntry
		fakeNVAPIFall   []archiveEntry
		fakeNVAPIINI    *archiveEntry
		companionByName = make(map[string][]archiveEntry)
	)

	for _, e := range entries {
		base := zipEntryBaseName(e.name)
		lower := strings.ToLower(base)
		switch {
		case lower == "optiscaler.dll":
			mainEntries = append(mainEntries, e)
		case lower == "nvngx.dll":
			mainFallbacks = append(mainFallbacks, e)
		case lower == "optiscaler.ini":
			if iniEntry == nil || entryDepth(e.name) < entryDepth(iniEntry.name) {
				iniEntry = new(e)
			}
		case lower == "nvngx.ini":
			if iniFallback == nil || entryDepth(e.name) < entryDepth(iniFallback.name) {
				iniFallback = new(e)
			}
		case lower == "nvapi64.dll":
			fakeNVAPIList = append(fakeNVAPIList, e)
		case lower == "fakenvapi.dll":
			fakeNVAPIFall = append(fakeNVAPIFall, e)
		case lower == "fakenvapi.ini":
			if fakeNVAPIINI == nil || entryDepth(e.name) < entryDepth(fakeNVAPIINI.name) {
				fakeNVAPIINI = new(e)
			}
		case isOptiScalerCompanionDLL(lower):
			companionByName[lower] = append(companionByName[lower], e)
		}
	}

	if len(mainEntries) == 0 && len(mainFallbacks) == 0 {
		return OptiScalerBundle{}, fmt.Errorf("%w: OptiScaler.dll in %s", ErrNotFoundInArchive, archivePath)
	}
	if iniEntry == nil {
		iniEntry = iniFallback
	}

	type extractKind uint8
	const (
		kindMain extractKind = iota
		kindCompanion
		kindINI
		kindFakeNVAPI
		kindFakeNVAPIINI
	)
	type plannedExtract struct {
		kind  extractKind
		slot  string // logical slot key for deduplication
		base  string
		rank  int // lower is more preferred
		entry archiveEntry
	}

	var plan []plannedExtract
	addRanked := func(kind extractKind, slot, base string, primary, fallback []archiveEntry) {
		rank := 0
		for _, e := range sortArchCandidates(primary, arch) {
			plan = append(plan, plannedExtract{kind: kind, slot: slot, base: base, rank: rank, entry: e})
			rank++
		}
		for _, e := range sortArchCandidates(fallback, arch) {
			plan = append(plan, plannedExtract{kind: kind, slot: slot, base: base, rank: rank, entry: e})
			rank++
		}
	}

	addRanked(kindMain, "main", "OptiScaler.dll", mainEntries, mainFallbacks)
	for lower, list := range companionByName {
		sorted := sortArchCandidates(list, arch)
		for rank, entry := range sorted {
			base := zipEntryBaseName(entry.name)
			if _, err := validateCacheFilename(base); err != nil {
				continue
			}
			plan = append(plan, plannedExtract{kind: kindCompanion, slot: lower, base: base, rank: rank, entry: entry})
		}
	}
	if iniEntry != nil {
		plan = append(plan, plannedExtract{kind: kindINI, slot: "ini", base: "OptiScaler.ini", entry: *iniEntry})
	}
	if len(fakeNVAPIList) > 0 || len(fakeNVAPIFall) > 0 {
		addRanked(kindFakeNVAPI, "fakenvapi", "nvapi64.dll", fakeNVAPIList, fakeNVAPIFall)
		if fakeNVAPIINI != nil {
			plan = append(plan, plannedExtract{kind: kindFakeNVAPIINI, slot: "fakenvapi_ini", base: "fakenvapi.ini", entry: *fakeNVAPIINI})
		}
	}

	// Extract in archive order so solid .7z blocks stream sequentially instead of re-decompressing.
	slices.SortFunc(plan, func(a, b plannedExtract) int {
		if c := cmp.Compare(a.entry.index, b.entry.index); c != 0 {
			return c
		}
		return cmp.Compare(a.rank, b.rank)
	})

	slog.Info("extracting OptiScaler bundle", "archive", archivePath, "arch", arch, "entries", len(plan))

	var (
		meta            cachedOptiScalerBundle
		bundle          OptiScalerBundle
		fakeNVAPIINIDst string
		fakeNVAPIINISHA string
		mainBestRank    = -1
		mainLastErr     error
		fakeBestRank    = -1
		compBestRank    = make(map[string]int, len(companionByName))
	)

	for _, item := range plan {
		if err := ctx.Err(); err != nil {
			return OptiScalerBundle{}, err
		}
		dst := filepath.Join(bundleDir, item.base)
		switch item.kind {
		case kindMain:
			if mainBestRank >= 0 && item.rank >= mainBestRank {
				continue
			}
			mainSHA, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr != nil {
				if errors.Is(extErr, ErrArchMismatch) || errors.Is(extErr, ErrInvalidPE) {
					mainLastErr = extErr
					continue
				}
				return OptiScalerBundle{}, extErr
			}
			mainBestRank = item.rank
			meta.MainDLL = item.base
			meta.MainSHA256 = mainSHA
			bundle.MainDLL = Result{
				Path:   dst,
				SHA256: mainSHA,
			}

		case kindCompanion:
			if prevRank, ok := compBestRank[item.slot]; ok && item.rank >= prevRank {
				continue
			}
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr != nil {
				// Skip wrong-architecture or non-PE companion binaries if an archive ships multi-arch builds.
				if errors.Is(extErr, ErrArchMismatch) || errors.Is(extErr, ErrInvalidPE) {
					slog.Debug("skipping OptiScaler companion DLL", "entry", item.entry.name, "reason", extErr)
					continue
				}
				return OptiScalerBundle{}, fmt.Errorf("companion DLL: %w", extErr)
			}
			compBestRank[item.slot] = item.rank
			if bundle.CompanionDLLs == nil {
				bundle.CompanionDLLs = make(map[string]string)
			}
			if meta.Companions == nil {
				meta.Companions = make(map[string]string)
			}
			bundle.CompanionDLLs[item.base] = dst
			meta.Companions[item.base] = sha

		case kindINI:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedINICap, nil)
			if extErr != nil {
				return OptiScalerBundle{}, extErr
			}
			bundle.DefaultINI = dst
			meta.DefaultINI = item.base
			meta.DefaultINISHA = sha

		case kindFakeNVAPI:
			if fakeBestRank >= 0 && item.rank >= fakeBestRank {
				continue
			}
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedDLLCap, &arch)
			if extErr == nil {
				fakeBestRank = item.rank
				bundle.FakeNVAPIDLL = dst
				meta.FakeNVAPIDLL = item.base
				meta.FakeNVAPISHA = sha
			} else if !errors.Is(extErr, ErrArchMismatch) && !errors.Is(extErr, ErrInvalidPE) {
				return OptiScalerBundle{}, extErr
			}

		case kindFakeNVAPIINI:
			sha, extErr := extractArchiveEntryAtomic(item.entry, archivePath, dst, maxExtractedINICap, nil)
			if extErr != nil {
				return OptiScalerBundle{}, extErr
			}
			fakeNVAPIINIDst = dst
			fakeNVAPIINISHA = sha
		}
	}

	if mainBestRank < 0 {
		if mainLastErr != nil {
			return OptiScalerBundle{}, mainLastErr
		}
		return OptiScalerBundle{}, fmt.Errorf("%w: OptiScaler.dll in %s", ErrNotFoundInArchive, archivePath)
	}

	if fakeNVAPIINIDst != "" {
		if bundle.FakeNVAPIDLL != "" {
			bundle.FakeNVAPIINI = fakeNVAPIINIDst
			meta.FakeNVAPIINI = "fakenvapi.ini"
			meta.FakeNVAPIISHA = fakeNVAPIINISHA
		} else {
			_ = os.Remove(fakeNVAPIINIDst)
		}
	}

	if err := safeio.WriteJSONAtomic(filepath.Join(bundleDir, ".bundle.json"), meta, 0o644); err != nil {
		return OptiScalerBundle{}, err
	}

	slog.Info("extracted OptiScaler bundle", "archive", filepath.Base(archivePath), "companions", len(bundle.CompanionDLLs), "default_ini", bundle.DefaultINI != "", "fakenvapi", bundle.FakeNVAPIDLL != "")
	return bundle, nil
}

func isOptiScalerCompanionDLL(lowerBase string) bool {
	if !strings.HasSuffix(lowerBase, ".dll") {
		return false
	}
	switch lowerBase {
	case "libxess.dll", "libxess_dx11.dll", "libxess_fg.dll", "libxell.dll":
		return true
	}
	return strings.HasPrefix(lowerBase, "amd_fidelityfx_")
}
