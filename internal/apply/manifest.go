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
	Version     int              `json:"version"`
	AppID       string           `json:"app_id"`
	GameName    string           `json:"game_name,omitempty"`
	TargetDir   string           `json:"target_dir"`
	AppliedAt      time.Time        `json:"applied_at"`
	PlanSummary    string           `json:"plan_summary,omitempty"`
	ApplySignature string           `json:"apply_signature,omitempty"`
	Files          []ManifestFile   `json:"files,omitempty"`
	UserReg     *UserRegManifest `json:"user_reg,omitempty"`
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
	return &m, nil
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
	return writeFileAtomic(path, data, 0o644)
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
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", fmt.Errorf("invalid target filename %q", name)
	}
	if strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("target filename %q must not contain path separators", name)
	}
	return trimmed, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".solas-apply-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if perm == 0 {
		perm = 0o644
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("commit file %s: %w", path, err)
	}
	cleanup = false
	return nil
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
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync %s: %w", dstPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", dstPath, err)
	}
	if perm == 0 {
		perm = 0o644
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return "", fmt.Errorf("chmod %s: %w", dstPath, err)
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		return "", fmt.Errorf("commit %s: %w", dstPath, err)
	}
	cleanup = false
	return hex.EncodeToString(h.Sum(nil)), nil
}
