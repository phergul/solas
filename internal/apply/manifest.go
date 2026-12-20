package apply

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

// ManifestVersion is the schema version stored in backup manifest.json files.
// Version 2 supports validated relative subpaths in RelPath and Mutable drift flags
// while remaining backwards-compatible with v1 manifests.
const ManifestVersion = 2

// FileAction describes how Solas affected a game directory file so Restore can undo it.
type FileAction string

const (
	ActionCreated  FileAction = "created"
	ActionReplaced FileAction = "replaced"
	ActionPatched  FileAction = "patched"
)

// ManifestFile records backup and hash metadata for one file in TargetDir.
type ManifestFile struct {
	RelPath        string      `json:"rel_path"`
	Action         FileAction  `json:"action"`
	Provider       string      `json:"provider,omitempty"`
	Role           string      `json:"role,omitempty"`
	Mutable        bool        `json:"mutable,omitempty"`
	BackupFile     string      `json:"backup_file,omitempty"`
	OriginalSHA256 string      `json:"original_sha256,omitempty"`
	OriginalMode   os.FileMode `json:"original_mode,omitempty"`
	AppliedSHA256  string      `json:"applied_sha256,omitempty"`
}

// UserRegManifest tracks surgical edits to a Proton prefix's user.reg file.
type UserRegManifest struct {
	Path       string               `json:"path"`
	BackupFile string               `json:"backup_file,omitempty"`
	Entries    []UserRegEntryBackup `json:"entries,omitempty"`
}

// Manifest is persisted atomically to ~/.local/share/solas/backups/<appid>/manifest.json
// before Solas modifies any file in a game directory or Wine prefix.
type Manifest struct {
	Version        int              `json:"version"`
	AppID          string           `json:"app_id"`
	GameName       string           `json:"game_name,omitempty"`
	TargetDir      string           `json:"target_dir"`
	AppliedAt      time.Time        `json:"applied_at,omitzero"`
	PlanSummary    string           `json:"plan_summary,omitempty"`
	ApplySignature string           `json:"apply_signature,omitempty"`
	Files          []ManifestFile   `json:"files,omitempty"`
	UserReg        *UserRegManifest `json:"user_reg,omitempty"`
}

// DefaultBackupsDir returns ~/.local/share/solas/backups (respecting XDG_DATA_HOME).
func DefaultBackupsDir() (string, error) {
	base, err := safeio.XDGDataHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "solas", "backups"), nil
}

// BackupDir returns the validated backup directory path for appID under baseDir.
func BackupDir(baseDir, appID string) (string, error) {
	id, err := safeio.ValidateAppID(appID)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Clean(baseDir), id), nil
}

// ManifestPath returns the manifest.json path for appID under baseDir.
func ManifestPath(baseDir, appID string) (string, error) {
	dir, err := BackupDir(baseDir, appID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "manifest.json"), nil
}

// LoadManifest reads the backup manifest for appID. Returns ErrNotApplied when missing.
func LoadManifest(baseDir, appID string) (*Manifest, error) {
	path, err := ManifestPath(baseDir, appID)
	if err != nil {
		return nil, err
	}
	var m Manifest
	exists, err := safeio.ReadJSON(path, &m)
	if err != nil {
		return nil, fmt.Errorf("load backup manifest %s: %w", path, err)
	}
	if !exists {
		return nil, ErrNotApplied
	}
	if err := validateManifest(&m, appID); err != nil {
		return nil, fmt.Errorf("invalid backup manifest %s: %w", path, err)
	}
	return &m, nil
}

func validateManifest(m *Manifest, expectedAppID string) error {
	if m.Version < 1 || m.Version > ManifestVersion {
		return fmt.Errorf("unsupported version %d", m.Version)
	}
	expectedID, err := safeio.ValidateAppID(expectedAppID)
	if err != nil {
		return err
	}
	if m.AppID != "" {
		manifestID, err := safeio.ValidateAppID(m.AppID)
		if err != nil {
			return err
		}
		if manifestID != expectedID {
			return fmt.Errorf("app ID mismatch: manifest has %q, expected %q", manifestID, expectedID)
		}
	}
	if strings.TrimSpace(m.TargetDir) == "" || strings.TrimSpace(m.TargetDir) == "." {
		return errors.New("empty target directory")
	}
	for i, f := range m.Files {
		normRel, err := validateRelPath(f.RelPath)
		if err != nil {
			return err
		}
		m.Files[i].RelPath = normRel
		if f.BackupFile != "" {
			if _, err := validateRelFilename(f.BackupFile); err != nil {
				return fmt.Errorf("invalid backup filename %q: %w", f.BackupFile, err)
			}
		}
		if (f.Action == ActionReplaced || f.Action == ActionPatched) && f.BackupFile == "" {
			return fmt.Errorf("missing backup filename for %s", normRel)
		}
	}
	if m.UserReg != nil {
		if m.UserReg.Path != "" && !strings.EqualFold(filepath.Base(m.UserReg.Path), "user.reg") {
			return fmt.Errorf("invalid user.reg path %q", m.UserReg.Path)
		}
		if m.UserReg.BackupFile != "" {
			if _, err := validateRelFilename(m.UserReg.BackupFile); err != nil {
				return fmt.Errorf("invalid user.reg backup filename %q: %w", m.UserReg.BackupFile, err)
			}
		}
	}
	return nil
}

// SaveManifest atomically writes m to <baseDir>/<appID>/manifest.json.
func SaveManifest(baseDir string, m Manifest) error {
	path, err := ManifestPath(baseDir, m.AppID)
	if err != nil {
		return err
	}
	if m.Version == 0 {
		m.Version = ManifestVersion
	}
	if err := safeio.WriteJSONAtomic(path, m, 0o644); err != nil {
		return fmt.Errorf("save backup manifest: %w", err)
	}
	return nil
}

func validateRelFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !safeio.IsValidFilename(trimmed) {
		return "", fmt.Errorf("invalid target filename %q", name)
	}
	return trimmed, nil
}

func copyFileAtomic(srcPath, dstPath string, perm os.FileMode) (string, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open source file %s: %w", srcPath, err)
	}
	defer src.Close()

	sha, _, err := safeio.WriteReaderAtomic(dstPath, src, perm)
	if err != nil {
		return "", fmt.Errorf("copy %s to %s: %w", srcPath, dstPath, err)
	}
	return sha, nil
}
