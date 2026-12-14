package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/config"
)

// ManifestVersion is the schema version stored in backup manifest.json files.
const ManifestVersion = 1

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
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "solas", "backups"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "solas", "backups"), nil
}

// BackupDir returns the validated backup directory path for appID under baseDir.
func BackupDir(baseDir, appID string) (string, error) {
	id, err := validateAppID(appID)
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
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotApplied
		}
		return nil, fmt.Errorf("read backup manifest %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse backup manifest %s: %w", path, err)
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
	expectedID, err := validateAppID(expectedAppID)
	if err != nil {
		return err
	}
	if m.AppID != "" {
		manifestID, err := validateAppID(m.AppID)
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
	for _, f := range m.Files {
		if _, err := validateRelFilename(f.RelPath); err != nil {
			return err
		}
		if f.BackupFile != "" {
			if _, err := validateRelFilename(f.BackupFile); err != nil {
				return fmt.Errorf("invalid backup filename %q: %w", f.BackupFile, err)
			}
		}
		if (f.Action == ActionReplaced || f.Action == ActionPatched) && f.BackupFile == "" {
			return fmt.Errorf("missing backup filename for %s", f.RelPath)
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
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal backup manifest: %w", err)
	}
	data = append(data, '\n')
	return config.WriteFileAtomic(path, data, 0o644)
}

func validateAppID(appID string) (string, error) {
	id := strings.TrimSpace(appID)
	if id == "" {
		return "", errors.New("app ID must not be empty")
	}
	for i := range len(id) {
		c := id[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isAlphaNum && c != '-' && c != '_' {
			return "", fmt.Errorf("invalid app ID %q", appID)
		}
	}
	return id, nil
}

func validateRelFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !config.IsValidFilename(trimmed) {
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

	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".solas-copy-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), src); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("copy %s to %s: %w", srcPath, dstPath, err)
	}
	if perm == 0 {
		perm = 0o644
	}
	if err := tmp.Chmod(perm); err != nil && !config.IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod %s: %w", dstPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync %s: %w", dstPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", dstPath, err)
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return "", fmt.Errorf("commit %s: %w", dstPath, err)
	}
	cleanup = false
	return hex.EncodeToString(h.Sum(nil)), nil
}
