package apply

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/config"
)

// validateRelPath validates and canonicalizes a slash-separated relative path
// inside a root directory, rejecting traversal, backslashes, and absolute paths.
func validateRelPath(raw string) (string, error) {
	norm := config.NormalizeRelPath(raw)
	if norm == "" {
		return "", fmt.Errorf("invalid relative path %q", raw)
	}
	return norm, nil
}

// backupFilenameForRelPath returns a collision-free flat filename under backupFilesDir
// for relPath. Single-segment paths keep their exact filename for readability and v1
// compatibility; nested subpaths use a deterministic hash prefix + basename.
func backupFilenameForRelPath(relPath string) string {
	if !strings.Contains(relPath, "/") {
		return relPath
	}
	sum := sha256.Sum256([]byte(relPath))
	return "sub_" + hex.EncodeToString(sum[:8]) + "_" + path.Base(relPath)
}

// rootStatExisting checks relPath inside root using Lstat/Stat so external or absolute
// symlinks are rejected by os.Root confinement. Returns (fi, exists, err).
func rootStatExisting(root *os.Root, relPath string) (os.FileInfo, bool, error) {
	lfi, err := root.Lstat(relPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		fi, statErr := root.Stat(relPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return nil, true, fmt.Errorf("target path %s is a broken symlink: %w", relPath, statErr)
			}
			return nil, true, fmt.Errorf("target path %s symlink rejected: %w", relPath, statErr)
		}
		return fi, true, nil
	}
	return lfi, true, nil
}

// rootSHA256File hashes a file confined within root and returns its hex SHA256 digest.
func rootSHA256File(root *os.Root, relPath string) (string, error) {
	f, err := root.Open(relPath)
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

// rootCopyToHostAtomic copies a file confined inside root atomically to an external
// host destination path (such as a backup file) and returns its hex SHA256 digest.
func rootCopyToHostAtomic(root *os.Root, relPath, dstPath string, perm os.FileMode) (string, error) {
	src, err := root.Open(relPath)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", relPath, err)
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
		return "", fmt.Errorf("copy %s to %s: %w", relPath, dstPath, err)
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

// rootCopyFromHostAtomic copies an external host source file atomically into relPath
// inside root, creating confined parent directories as needed, and returns its hex SHA256 digest.
func rootCopyFromHostAtomic(srcPath string, root *os.Root, relPath string, perm os.FileMode) (string, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open source file %s: %w", srcPath, err)
	}
	defer src.Close()

	return rootWriteReaderAtomic(root, relPath, src, perm)
}

// rootWriteBytesAtomic writes data atomically into relPath inside root, creating
// confined parent directories as needed, and returns its hex SHA256 digest.
func rootWriteBytesAtomic(root *os.Root, relPath string, data []byte, perm os.FileMode) (string, error) {
	if perm == 0 {
		perm = 0o644
	}
	tmp, tmpRel, err := createTempInRoot(root, relPath, perm)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpRel)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write %s: %w", relPath, err)
	}
	if err := tmp.Chmod(perm); err != nil && !config.IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod %s: %w", relPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync %s: %w", relPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", relPath, err)
	}
	if err := root.Rename(tmpRel, relPath); err != nil {
		return "", fmt.Errorf("commit %s: %w", relPath, err)
	}
	cleanup = false
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func rootWriteReaderAtomic(root *os.Root, relPath string, src io.Reader, perm os.FileMode) (string, error) {
	if perm == 0 {
		perm = 0o644
	}
	tmp, tmpRel, err := createTempInRoot(root, relPath, perm)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpRel)
		}
	}()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), src); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("copy to %s: %w", relPath, err)
	}
	if err := tmp.Chmod(perm); err != nil && !config.IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod %s: %w", relPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync %s: %w", relPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", relPath, err)
	}
	if err := root.Rename(tmpRel, relPath); err != nil {
		return "", fmt.Errorf("commit %s: %w", relPath, err)
	}
	cleanup = false
	return hex.EncodeToString(h.Sum(nil)), nil
}

func createTempInRoot(root *os.Root, relPath string, perm os.FileMode) (*os.File, string, error) {
	dir := path.Dir(relPath)
	if dir != "." && dir != "" {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return nil, "", fmt.Errorf("create directory %s: %w", dir, err)
		}
	}

	var rnd [8]byte
	for range 32 {
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, "", fmt.Errorf("generate temp filename: %w", err)
		}
		tmpName := ".solas-tmp-" + hex.EncodeToString(rnd[:]) + ".tmp"
		tmpRel := tmpName
		if dir != "." && dir != "" {
			tmpRel = dir + "/" + tmpName
		}
		f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err == nil {
			return f, tmpRel, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", fmt.Errorf("create temp file for %s: %w", relPath, err)
		}
	}
	return nil, "", fmt.Errorf("create temp file for %s: exhausted unique attempts", relPath)
}

// pruneEmptyParentDirs walks upward from relPath's parent directory inside root and removes
// empty directories, stopping at the first non-empty directory or root itself.
func pruneEmptyParentDirs(root *os.Root, relPath string) {
	dir := path.Dir(relPath)
	for dir != "." && dir != "" && dir != "/" {
		if err := root.Remove(dir); err != nil {
			return
		}
		dir = path.Dir(dir)
	}
}
