package apply

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sync/errgroup"
)

// DriftKind classifies how a deployed mod file diverged from its recorded manifest.
type DriftKind string

const (
	DriftMissing  DriftKind = "missing"
	DriftModified DriftKind = "modified"
)

// DriftedFile describes one deployed file whose on-disk state no longer matches the manifest.
type DriftedFile struct {
	RelPath        string    `json:"rel_path"`
	Kind           DriftKind `json:"kind"`
	Provider       string    `json:"provider,omitempty"`
	Role           string    `json:"role,omitempty"`
	ExpectedSHA256 string    `json:"expected_sha256,omitempty"`
	ActualSHA256   string    `json:"actual_sha256,omitempty"`
}

// DriftReport summarizes whether deployed mod files on disk still match the backup manifest.
type DriftReport struct {
	Drifted          bool          `json:"drifted"`
	TargetDirMissing bool          `json:"target_dir_missing,omitempty"`
	Files            []DriftedFile `json:"files,omitempty"`
}

// Summary returns a concise, plain-text description of drifted files suitable for CLI and UI labels.
func (r DriftReport) Summary() string {
	if !r.Drifted {
		return ""
	}
	if r.TargetDirMissing {
		return "Target directory missing"
	}
	var missing, modified []string
	for _, f := range r.Files {
		switch f.Kind {
		case DriftMissing:
			missing = append(missing, f.RelPath)
		case DriftModified:
			modified = append(modified, f.RelPath)
		}
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, "Missing: "+strings.Join(missing, ", "))
	}
	if len(modified) > 0 {
		parts = append(parts, "Modified: "+strings.Join(modified, ", "))
	}
	if len(parts) == 0 {
		return "Applied files changed"
	}
	return strings.Join(parts, "; ")
}

func isManifestMutableFile(f ManifestFile) bool {
	return f.Mutable || strings.EqualFold(f.Role, "ini") || f.Action == ActionPatched
}

// CheckDrift compares the files recorded in m against their current state in m.TargetDir.
// Deployed DLLs, addons, and assets are checked for both presence and SHA256 match against AppliedSHA256.
// Mutable config files (such as INIs) are checked for presence only because mods rewrite them at runtime.
func CheckDrift(m *Manifest) (DriftReport, error) {
	if m == nil || len(m.Files) == 0 {
		return DriftReport{}, nil
	}

	targetDir := filepath.Clean(strings.TrimSpace(m.TargetDir))
	if targetDir == "." {
		return DriftReport{Drifted: true, TargetDirMissing: true}, nil
	}

	dirInfo, err := os.Stat(targetDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DriftReport{Drifted: true, TargetDirMissing: true}, nil
		}
		return DriftReport{}, fmt.Errorf("stat target directory %s: %w", targetDir, err)
	}
	if !dirInfo.IsDir() {
		return DriftReport{Drifted: true, TargetDirMissing: true}, nil
	}

	targetRoot, err := os.OpenRoot(targetDir)
	if err != nil {
		return DriftReport{}, fmt.Errorf("open target directory %s: %w", targetDir, err)
	}
	defer targetRoot.Close()

	var report DriftReport
	for _, f := range m.Files {
		relPath, err := validateRelPath(f.RelPath)
		if err != nil {
			return DriftReport{}, fmt.Errorf("check drift %s: %w", f.RelPath, err)
		}
		fi, exists, statErr := rootStatExisting(targetRoot, relPath)
		if statErr != nil {
			return DriftReport{}, fmt.Errorf("stat deployed file %s: %w", relPath, statErr)
		}
		if !exists {
			report.Files = append(report.Files, DriftedFile{
				RelPath:        relPath,
				Kind:           DriftMissing,
				Provider:       f.Provider,
				Role:           f.Role,
				ExpectedSHA256: f.AppliedSHA256,
			})
			continue
		}
		if fi.IsDir() {
			report.Files = append(report.Files, DriftedFile{
				RelPath:        relPath,
				Kind:           DriftModified,
				Provider:       f.Provider,
				Role:           f.Role,
				ExpectedSHA256: f.AppliedSHA256,
			})
			continue
		}

		// Skip content hashing for mutable config files since mods update them in-game.
		if isManifestMutableFile(f) || f.AppliedSHA256 == "" {
			continue
		}

		actualSHA, hashErr := rootSHA256File(targetRoot, relPath)
		if hashErr != nil {
			return DriftReport{}, fmt.Errorf("hash deployed file %s: %w", relPath, hashErr)
		}
		if !strings.EqualFold(actualSHA, f.AppliedSHA256) {
			report.Files = append(report.Files, DriftedFile{
				RelPath:        relPath,
				Kind:           DriftModified,
				Provider:       f.Provider,
				Role:           f.Role,
				ExpectedSHA256: f.AppliedSHA256,
				ActualSHA256:   actualSHA,
			})
		}
	}

	report.Drifted = report.TargetDirMissing || len(report.Files) > 0
	return report, nil
}

// CheckAllStatus inspects deployment and drift status for each AppID in appIDs concurrently,
// returning results in the same index order as appIDs.
func (m *Manager) CheckAllStatus(ctx context.Context, appIDs []string) []State {
	results := make([]State, len(appIDs))
	if len(appIDs) == 0 {
		return results
	}

	limit := min(max(runtime.NumCPU(), 2), 8)
	var g errgroup.Group
	g.SetLimit(limit)

	for i, appID := range appIDs {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			st, err := m.Status(appID)
			if err != nil {
				slog.Warn("failed to check mod status during scan", "app_id", appID, "err", err)
				return nil
			}
			results[i] = st
			return nil
		})
	}

	_ = g.Wait()
	return results
}
