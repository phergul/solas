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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/config"
)

const (
	defaultUserAgent   = "Solas/0.1"
	defaultMaxBytes    = 512 << 20 // 512 MiB cap for downloaded archives/DLLs
	maxExtractedDLLCap = 256 << 20 // 256 MiB cap for a single extracted DLL
)

var (
	// ErrChecksumMismatch indicates a file's SHA256 did not match its expected digest.
	ErrChecksumMismatch = errors.New("sha256 checksum mismatch")
	// ErrMissingSource indicates an artifact is neither cached nor configured with a source path or URL.
	ErrMissingSource = errors.New("artifact not in cache and no download URL or local path configured")
	// ErrNotFoundInArchive indicates the expected file was not found inside an archive.
	ErrNotFoundInArchive = errors.New("expected file not found in archive")
	// ErrArchMismatch indicates a PE binary does not match the requested CPU architecture.
	ErrArchMismatch = errors.New("PE architecture mismatch")
	// ErrInvalidPE indicates a file is not a valid Windows PE binary.
	ErrInvalidPE = errors.New("invalid PE binary")
)

// ArtifactSpec identifies a downloadable or locally provided artifact.
type ArtifactSpec struct {
	Name      string
	URL       string
	SHA256    string
	LocalPath string
}

// Result describes a verified artifact ready on disk.
type Result struct {
	Path      string
	SHA256    string
	FromCache bool
}

// ShadersPaths holds the shared ReShade shader and texture directories.
type ShadersPaths struct {
	Root     string
	Shaders  string
	Textures string
}

// Client downloads, verifies, and caches artifacts in a local directory.
type Client struct {
	CacheDir   string
	HTTPClient *http.Client
	UserAgent  string
	MaxBytes   int64
}

// DefaultCacheDir returns ~/.cache/solas (respecting XDG_CACHE_HOME).
func DefaultCacheDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "solas"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".cache", "solas"), nil
}

// DefaultDownloadsDir returns ~/.cache/solas/downloads.
func DefaultDownloadsDir() (string, error) {
	base, err := DefaultCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "downloads"), nil
}

// DefaultShadersDir returns ~/.local/share/solas/shaders (respecting XDG_DATA_HOME).
func DefaultShadersDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "solas", "shaders"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "solas", "shaders"), nil
}

// EnsureShadersLayout ensures <root>/Shaders and <root>/Textures exist on disk.
func EnsureShadersLayout(root string) (ShadersPaths, error) {
	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." {
		return ShadersPaths{}, errors.New("shaders directory must not be empty")
	}
	paths := ShadersPaths{
		Root:     cleanRoot,
		Shaders:  filepath.Join(cleanRoot, "Shaders"),
		Textures: filepath.Join(cleanRoot, "Textures"),
	}
	if err := os.MkdirAll(paths.Shaders, 0o755); err != nil {
		return ShadersPaths{}, fmt.Errorf("create shaders directory: %w", err)
	}
	if err := os.MkdirAll(paths.Textures, 0o755); err != nil {
		return ShadersPaths{}, fmt.Errorf("create textures directory: %w", err)
	}
	return paths, nil
}

// NewClient constructs a fetch Client backed by cacheDir.
func NewClient(cacheDir string) *Client {
	return &Client{
		CacheDir: filepath.Clean(cacheDir),
		HTTPClient: &http.Client{
			Timeout: 2 * time.Minute,
		},
		UserAgent: defaultUserAgent,
		MaxBytes:  defaultMaxBytes,
	}
}

// DefaultClient opens a fetch Client rooted at ~/.cache/solas/downloads.
func DefaultClient() (*Client, error) {
	dir, err := DefaultDownloadsDir()
	if err != nil {
		return nil, err
	}
	return NewClient(dir), nil
}

// ArtifactPath validates name and returns its absolute path inside CacheDir.
func (c *Client) ArtifactPath(name string) (string, error) {
	clean, err := validateCacheFilename(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(c.CacheDir, clean), nil
}

// Ensure guarantees that spec is present on disk and SHA256-verified.
func (c *Client) Ensure(ctx context.Context, spec ArtifactSpec) (Result, error) {
	expected, err := parseExpectedSHA256(spec.SHA256)
	if err != nil {
		return Result{}, err
	}

	if localPath := strings.TrimSpace(spec.LocalPath); localPath != "" {
		actual, err := verifyFileOptional(localPath, expected)
		if err != nil {
			return Result{}, err
		}
		return Result{Path: localPath, SHA256: actual, FromCache: true}, nil
	}

	cachedPath, err := c.ArtifactPath(spec.Name)
	if err != nil {
		return Result{}, err
	}

	lockPath := filepath.Join(c.CacheDir, ".locks", filepath.Base(cachedPath)+".lock")
	if unlock, lockErr := config.AcquireFileLock(lockPath); lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire cache lock; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	if fi, statErr := os.Stat(cachedPath); statErr == nil && !fi.IsDir() && fi.Size() > 0 {
		actual, hashErr := SHA256File(cachedPath)
		if hashErr != nil {
			return Result{}, hashErr
		}
		switch {
		case expected != "" && actual == expected:
			return Result{Path: cachedPath, SHA256: actual, FromCache: true}, nil
		case expected != "" && actual != expected:
			if strings.TrimSpace(spec.URL) == "" {
				return Result{}, fmt.Errorf("%w: cached %s got %s want %s", ErrChecksumMismatch, spec.Name, actual, expected)
			}
			_ = os.Remove(cachedPath)
			_ = os.Remove(sidecarPath(cachedPath))
		default:
			if sidecar, ok := readSidecarSHA256(cachedPath); ok && sidecar != actual {
				if strings.TrimSpace(spec.URL) == "" {
					return Result{}, fmt.Errorf("%w: cached %s got %s sidecar %s", ErrChecksumMismatch, spec.Name, actual, sidecar)
				}
				_ = os.Remove(cachedPath)
				_ = os.Remove(sidecarPath(cachedPath))
			} else if !ok && strings.TrimSpace(spec.URL) != "" {
				// Missing/corrupt sidecar when a download URL is available: re-fetch to re-establish integrity.
				_ = os.Remove(cachedPath)
				_ = os.Remove(sidecarPath(cachedPath))
			} else {
				return Result{Path: cachedPath, SHA256: actual, FromCache: true}, nil
			}
		}
	}

	rawURL := strings.TrimSpace(spec.URL)
	if rawURL == "" {
		return Result{}, fmt.Errorf("%w: %s (expected at %s)", ErrMissingSource, spec.Name, cachedPath)
	}

	actual, err := c.downloadAtomic(ctx, rawURL, cachedPath, expected)
	if err != nil {
		return Result{}, err
	}
	if sidecarErr := writeSidecarSHA256(cachedPath, actual); sidecarErr != nil {
		slog.Warn("failed to write sha256 sidecar", "path", cachedPath, "err", sidecarErr)
	}

	return Result{
		Path:      cachedPath,
		SHA256:    actual,
		FromCache: false,
	}, nil
}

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
	if err := validateDownloadURL(rawURL); err != nil {
		return "", "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", 0, fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	if userAgent == "" {
		userAgent = defaultUserAgent
	}
	req.Header.Set("User-Agent", userAgent)

	if httpClient == nil {
		httpClient = defaultFetchHTTPClient
	}
	httpClient = noDowngradeHTTPClient(httpClient)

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

	if err := tmp.Chmod(0o644); err != nil && !config.IsUnsupportedChmodErr(err) {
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
	for i := range len(norm) {
		c := norm[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return "", fmt.Errorf("%w: invalid sha256 character %q", ErrChecksumMismatch, c)
		}
	}
	return norm, nil
}

func validateDownloadURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid download URL %q", rawURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
		return fmt.Errorf("insecure HTTP download URL rejected: %s", rawURL)
	default:
		return fmt.Errorf("unsupported download URL scheme %q in %s", u.Scheme, rawURL)
	}
}

func noDowngradeHTTPClient(hc *http.Client) *http.Client {
	origCheckRedirect := hc.CheckRedirect
	clone := *hc
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
			return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL)
		}
		if err := validateDownloadURL(req.URL.String()); err != nil {
			return err
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}
	return &clone
}

func validateCacheFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !config.IsValidFilename(trimmed) {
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
	return config.WriteFileAtomic(sidecarPath(path), []byte(digest+"\n"), 0o644)
}
