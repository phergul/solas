package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

var defaultFetchHTTPClient = &http.Client{Timeout: 2 * time.Minute}

func (c *Client) downloadAtomic(ctx context.Context, rawURL, destPath, expectedSHA string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("create cache directory: %w", err)
	}
	limit := c.MaxBytes
	if limit <= 0 {
		limit = defaultMaxBytes
	}
	slog.Info("downloading artifact", "url", rawURL, "dest", destPath)
	stage := "Downloading " + filepath.Base(destPath)
	tmpName, actual, n, err := streamDownloadToTemp(ctx, c.HTTPClient, c.UserAgent, rawURL, filepath.Dir(destPath), ".solas-dl-*.tmp", limit, expectedSHA, stage)
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("commit cached file %s: %w", destPath, err)
	}
	slog.Info("downloaded artifact", "dest", destPath, "bytes", n, "sha256", actual[:12])
	return actual, nil
}

func streamDownloadToTemp(
	ctx context.Context,
	httpClient *http.Client,
	userAgent string,
	rawURL string,
	dir string,
	pattern string,
	limit int64,
	expectedSHA string,
	progressStage string,
) (string, string, int64, error) {
	if err := safeio.ValidateHTTPSURL(rawURL); err != nil {
		return "", "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", 0, fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	if userAgent == "" {
		userAgent = safeio.UserAgent
	}
	req.Header.Set("User-Agent", userAgent)

	if httpClient == nil {
		httpClient = defaultFetchHTTPClient
	}
	httpClient = safeio.NoDowngradeClient(httpClient)

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", 0, fmt.Errorf("download %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("download %s: unexpected HTTP status %d", rawURL, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", "", 0, fmt.Errorf("create temp download file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if limit <= 0 {
		limit = defaultMaxBytes
	}
	hasher := sha256.New()
	var src io.Reader = io.LimitReader(resp.Body, limit+1)
	if progressStage != "" {
		src = newProgressReader(ctx, src, progressStage, resp.ContentLength)
	}
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), src)
	if copyErr != nil {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("stream download %s: %w", rawURL, copyErr)
	}
	if n > limit {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("download %s exceeded size limit of %d bytes", rawURL, limit)
	}
	if n == 0 {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("download %s returned empty body", rawURL)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && actual != expectedSHA {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("%w: %s got %s want %s", ErrChecksumMismatch, rawURL, actual, expectedSHA)
	}

	if err := tmp.Chmod(0o644); err != nil && !safeio.IsUnsupportedChmodErr(err) {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("chmod temp download: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", "", 0, fmt.Errorf("sync temp download: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", 0, fmt.Errorf("close temp download: %w", err)
	}
	cleanup = false
	return tmpName, actual, n, nil
}

// SHA256File computes the lowercase hex SHA256 digest of the file at path.
func SHA256File(path string) (string, error) {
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

// VerifySHA256 checks that path's SHA256 matches expectedHex (case-insensitive).
func VerifySHA256(path, expectedHex string) (string, error) {
	expected := normalizeSHA256(expectedHex)
	if expected == "" {
		return "", errors.New("expected sha256 must not be empty")
	}
	actual, err := SHA256File(path)
	if err != nil {
		return "", err
	}
	if actual != expected {
		return actual, fmt.Errorf("%w: %s got %s want %s", ErrChecksumMismatch, path, actual, expected)
	}
	return actual, nil
}

func verifyFileOptional(path, expectedSHA string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", fmt.Errorf("artifact path %s is a directory", path)
	}
	actual, err := SHA256File(path)
	if err != nil {
		return "", err
	}
	if expectedSHA != "" && actual != expectedSHA {
		return "", fmt.Errorf("%w: %s got %s want %s", ErrChecksumMismatch, path, actual, expectedSHA)
	}
	return actual, nil
}

func normalizeSHA256(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "sha256:")
	return strings.TrimSpace(s)
}

func parseExpectedSHA256(s string) (string, error) {
	norm := normalizeSHA256(s)
	if norm == "" {
		return "", nil
	}
	if len(norm) != 64 {
		return "", fmt.Errorf("%w: invalid sha256 length (%d)", ErrChecksumMismatch, len(norm))
	}
	if _, err := hex.DecodeString(norm); err != nil {
		return "", fmt.Errorf("%w: invalid sha256: %w", ErrChecksumMismatch, err)
	}
	return norm, nil
}

func validateCacheFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !safeio.IsValidFilename(trimmed) {
		return "", fmt.Errorf("invalid artifact cache name %q", name)
	}
	return trimmed, nil
}

func isSafeVersionToken(v string) bool {
	if v == "" || v == "." || v == ".." || strings.Contains(v, "..") {
		return false
	}
	for i := range len(v) {
		c := v[i]
		if c < 0x20 || c == 0x7f {
			return false
		}
		switch c {
		case '/', '\\', '?', '#', ' ', '\t', '\r', '\n':
			return false
		}
	}
	return true
}

func sidecarPath(path string) string {
	return path + ".sha256"
}

func readSidecarSHA256(path string) (string, bool) {
	raw, err := os.ReadFile(sidecarPath(path))
	if err != nil {
		return "", false
	}
	digest := normalizeSHA256(string(raw))
	if len(digest) != 64 {
		return "", false
	}
	return digest, true
}

func writeSidecarSHA256(path, digest string) error {
	return safeio.WriteFileAtomic(sidecarPath(path), []byte(digest+"\n"), 0o644)
}
