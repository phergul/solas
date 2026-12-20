package fetch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bodgit/sevenzip"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
)

type archiveEntry struct {
	index int
	name  string
	open  func() (io.ReadCloser, error)
}

func openArchiveEntries(label, archivePath string) ([]archiveEntry, io.Closer, error) {
	if isSevenZipArchive(archivePath) {
		zr, err := sevenzip.OpenReader(archivePath)
		if err != nil {
			return nil, nil, fmt.Errorf("open %s archive %s as 7z: %w", label, archivePath, err)
		}
		entries := make([]archiveEntry, 0, len(zr.File))
		for i, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			file := f
			entries = append(entries, archiveEntry{
				index: i,
				name:  file.Name,
				open:  file.Open,
			})
		}
		return entries, zr, nil
	}
	if zr, err := zip.OpenReader(archivePath); err == nil {
		entries := make([]archiveEntry, 0, len(zr.File))
		for i, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			file := f
			entries = append(entries, archiveEntry{
				index: i,
				name:  file.Name,
				open:  file.Open,
			})
		}
		return entries, zr, nil
	}
	return nil, nil, fmt.Errorf("open %s archive %s: unsupported or corrupt archive format (expected .7z or .zip)", label, archivePath)
}

func extractArchiveEntryAtomic(e archiveEntry, archivePath, destPath string, limit int64, verifyArch *inspect.Arch) (string, error) {
	rc, err := e.open()
	if err != nil {
		return "", fmt.Errorf("read %s from %s: %w", e.name, archivePath, err)
	}
	defer rc.Close()

	sha, err := extractReaderAtomic(rc, e.name, destPath, limit, verifyArch)
	if err != nil {
		return "", fmt.Errorf("extract %s from %s: %w", e.name, archivePath, err)
	}
	return sha, nil
}

// extractReaderAtomic streams r into a temp file beside destPath while computing SHA256,
// optionally verifies PE architecture directly on the temp file, and atomically renames to destPath.
func extractReaderAtomic(r io.Reader, entryName, destPath string, limit int64, verifyArch *inspect.Arch) (string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("create extract directory: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".solas-extract-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp extract file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, limit+1))
	if err != nil {
		_ = tmp.Close()
		return "", err
	}
	if n > limit {
		_ = tmp.Close()
		return "", fmt.Errorf("entry %s exceeds size limit of %d bytes", entryName, limit)
	}
	if n == 0 {
		_ = tmp.Close()
		return "", fmt.Errorf("entry %s is empty", entryName)
	}

	if verifyArch != nil {
		pf, peErr := pe.NewFile(tmp)
		if peErr != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("%w: %w", ErrInvalidPE, peErr)
		}
		if archErr := checkPEMachine(pf.FileHeader.Machine, *verifyArch); archErr != nil {
			_ = tmp.Close()
			return "", archErr
		}
	}

	if err := tmp.Chmod(0o644); err != nil && !config.IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return "", err
	}
	cleanup = false
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func zipEntryBaseName(name string) string {
	normalized := strings.ReplaceAll(name, `\`, "/")
	return path.Base(normalized)
}

func entryDepth(name string) int {
	start := 0
	for start < len(name) && (name[start] == '/' || name[start] == '\\') {
		start++
	}
	end := len(name)
	for end > start && (name[end-1] == '/' || name[end-1] == '\\') {
		end--
	}
	depth := 0
	for i := start; i < end; i++ {
		if name[i] == '/' || name[i] == '\\' {
			depth++
		}
	}
	return depth
}

func isSevenZipArchive(archivePath string) bool {
	f, err := os.Open(archivePath)
	if err != nil {
		return false
	}
	defer f.Close()

	var hdr [6]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil || n < len(sevenZipSignature) {
		return false
	}
	return bytes.Equal(hdr[:], sevenZipSignature)
}

func urlPathBase(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if u, err := url.Parse(trimmed); err == nil && u.Path != "" {
		return path.Base(u.Path)
	}
	return path.Base(trimmed)
}

func verifyPEArchFile(path string, want inspect.Arch) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrInvalidPE, path, err)
	}
	defer f.Close()
	return checkPEMachine(f.FileHeader.Machine, want)
}

func checkPEMachine(machine uint16, want inspect.Arch) error {
	got := inspect.ArchFromMachine(machine)
	if want != "" && want != inspect.ArchUnknown && got != want {
		return fmt.Errorf("%w: got %s want %s", ErrArchMismatch, got, want)
	}
	return nil
}

// ensureExtractedDLL checks for a valid cached extracted DLL (sidecar SHA256 + PE arch),
// or invokes extractFn to produce it atomically and records its sidecar digest.
func (c *Client) ensureExtractedDLL(archiveRes Result, cacheName string, arch inspect.Arch, extractFn func(destPath string) (string, error)) (Result, error) {
	prefix := archiveRes.SHA256
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	extractedPath := filepath.Join(c.CacheDir, "extracted", prefix+"-"+cacheName)

	lockPath := extractedPath + ".lock"
	if unlock, lockErr := config.AcquireFileLock(lockPath); lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire extracted DLL lock; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	if fi, statErr := os.Stat(extractedPath); statErr == nil && !fi.IsDir() && fi.Size() > 0 {
		if actual, hashErr := SHA256File(extractedPath); hashErr == nil {
			if sidecar, ok := readSidecarSHA256(extractedPath); ok && sidecar == actual {
				if verifyPEArchFile(extractedPath, arch) == nil {
					return Result{
						Path:      extractedPath,
						SHA256:    actual,
						FromCache: archiveRes.FromCache,
					}, nil
				}
			}
		}
	}

	dllSHA, err := extractFn(extractedPath)
	if err != nil {
		return Result{}, err
	}
	if sidecarErr := writeSidecarSHA256(extractedPath, dllSHA); sidecarErr != nil {
		slog.Warn("failed to write extracted DLL sha256 sidecar", "path", extractedPath, "err", sidecarErr)
	}

	return Result{
		Path:      extractedPath,
		SHA256:    dllSHA,
		FromCache: archiveRes.FromCache,
	}, nil
}
