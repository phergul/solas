package fetch

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/safeio"
)

// CachedFile describes an artifact currently stored in the downloads cache.
type CachedFile struct {
	Name    string
	Path    string
	Size    int64
	ModTime time.Time
	Kind    string
	Version string
}

// CacheSummary summarizes the contents of the downloads cache directory.
type CacheSummary struct {
	Dir                string
	Files              []CachedFile
	TotalBytes         int64
	ReShadeVersions    []string
	OptiScalerVersions []string
	SpecialKVersions   []string
}

// InspectCache scans CacheDir for downloaded artifacts and extracts known ReShade/OptiScaler versions.
func (c *Client) InspectCache() (CacheSummary, error) {
	summary := CacheSummary{Dir: c.CacheDir}

	entries, err := os.ReadDir(c.CacheDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return summary, nil
		}
		return summary, fmt.Errorf("read cache directory %s: %w", c.CacheDir, err)
	}

	rsSeen := make(map[string]struct{})
	optiSeen := make(map[string]struct{})
	skSeen := make(map[string]struct{})

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".sha256") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}

		kind, ver := classifyCachedArtifact(name)
		summary.Files = append(summary.Files, CachedFile{
			Name:    name,
			Path:    filepath.Join(c.CacheDir, name),
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Kind:    kind,
			Version: ver,
		})
		summary.TotalBytes += info.Size()

		switch kind {
		case "ReShade", "ReShade Addon":
			if ver != "" {
				rsSeen[ver] = struct{}{}
			}
		case "OptiScaler":
			if ver != "" {
				optiSeen[ver] = struct{}{}
			}
		case "Special K":
			if ver != "" {
				skSeen[ver] = struct{}{}
			}
		}
	}

	slices.SortFunc(summary.Files, func(a, b CachedFile) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	summary.ReShadeVersions = slices.Collect(maps.Keys(rsSeen))
	slices.SortFunc(summary.ReShadeVersions, catalog.CompareVersionsDesc)

	summary.OptiScalerVersions = slices.Collect(maps.Keys(optiSeen))
	slices.SortFunc(summary.OptiScalerVersions, catalog.CompareVersionsDesc)

	summary.SpecialKVersions = slices.Collect(maps.Keys(skSeen))
	slices.SortFunc(summary.SpecialKVersions, catalog.CompareVersionsDesc)

	return summary, nil
}

// RemoveLegacyExtracted removes any leftover CacheDir/extracted directory created by older
// versions of Solas.
func (c *Client) RemoveLegacyExtracted() {
	if strings.TrimSpace(c.CacheDir) == "" {
		return
	}
	_ = os.RemoveAll(filepath.Join(c.CacheDir, "extracted"))
}

// DeleteCachedFile removes a single cached download and its SHA256 sidecar from CacheDir.
func (c *Client) DeleteCachedFile(name string) error {
	clean, err := validateCacheFilename(name)
	if err != nil {
		return err
	}
	if strings.HasPrefix(clean, ".") || strings.HasSuffix(clean, ".sha256") {
		return fmt.Errorf("invalid artifact cache name %q", name)
	}

	target := filepath.Join(c.CacheDir, clean)
	lockPath := filepath.Join(c.CacheDir, ".locks", clean+".lock")
	if unlock, lockErr := safeio.AcquireFileLock(lockPath); lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire cache lock for delete; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	if fi, statErr := os.Lstat(target); statErr == nil && fi.IsDir() {
		return fmt.Errorf("cache target %q is a directory", clean)
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove cached file %s: %w", clean, err)
	}
	if err := os.Remove(sidecarPath(target)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove sidecar for %s: %w", clean, err)
	}
	return nil
}

// ClearCache removes all cached downloads, sidecars, and any legacy extracted files inside CacheDir.
func (c *Client) ClearCache() (int, error) {
	entries, err := os.ReadDir(c.CacheDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("read cache directory %s: %w", c.CacheDir, err)
	}

	removed := 0
	for _, entry := range entries {
		name := entry.Name()
		target := filepath.Join(c.CacheDir, name)
		if entry.IsDir() {
			if name == "extracted" {
				if err := os.RemoveAll(target); err != nil {
					return removed, fmt.Errorf("remove %s: %w", target, err)
				}
			}
			continue
		}
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, fmt.Errorf("remove %s: %w", target, err)
		}
		if !strings.HasSuffix(name, ".sha256") && !strings.HasPrefix(name, ".") {
			removed++
		}
	}
	return removed, nil
}

func classifyCachedArtifact(name string) (kind, version string) {
	if rest, ok := strings.CutPrefix(name, "ReShade_Setup_"); ok {
		if ver, ok := strings.CutSuffix(rest, "_Addon.exe"); ok && ver != "" {
			return "ReShade Addon", ver
		}
		if ver, ok := strings.CutSuffix(rest, ".exe"); ok && ver != "" {
			return "ReShade", ver
		}
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "optiscaler") {
		ver := strings.TrimSuffix(strings.TrimSuffix(name, ".7z"), ".zip")
		ver = strings.TrimPrefix(ver, "OptiScaler_")
		ver = strings.TrimPrefix(ver, "optiscaler_")
		return "OptiScaler", ver
	}
	if strings.HasPrefix(lower, "specialk") {
		ver := strings.TrimSuffix(strings.TrimSuffix(name, ".7z"), ".zip")
		ver = strings.TrimPrefix(ver, "SpecialK_")
		ver = strings.TrimPrefix(ver, "specialk_")
		if strings.EqualFold(ver, "specialk") {
			ver = ""
		}
		return "Special K", ver
	}
	if (strings.HasPrefix(lower, "luma-") || strings.HasPrefix(lower, "luma_")) && strings.HasSuffix(lower, ".zip") {
		return "Luma", ""
	}
	if strings.HasSuffix(lower, ".addon64") || strings.HasSuffix(lower, ".addon32") {
		return "RenoDX", ""
	}
	if strings.Contains(lower, "d3dcompiler_47") {
		return "d3dcompiler_47", ""
	}
	return "Other", ""
}
