package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultUserAgent   = "Solas/0.1"
	defaultMaxBytes    = 128 << 20 // 128 MiB cap for downloaded archives/DLLs
	maxExtractedDLLCap = 64 << 20  // 64 MiB cap for a single extracted DLL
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
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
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
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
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
	expected := normalizeSHA256(spec.SHA256)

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
			} else {
				return Result{Path: cachedPath, SHA256: actual, FromCache: true}, nil
			}
		}
	}

	url := strings.TrimSpace(spec.URL)
	if url == "" {
		return Result{}, fmt.Errorf("%w: %s (expected at %s)", ErrMissingSource, spec.Name, cachedPath)
	}

	actual, err := c.downloadAtomic(ctx, url, cachedPath, expected)
	if err != nil {
		return Result{}, err
	}
	_ = writeSidecarSHA256(cachedPath, actual)

	return Result{
		Path:      cachedPath,
		SHA256:    actual,
		FromCache: false,
	}, nil
}

var defaultFetchHTTPClient = &http.Client{Timeout: 2 * time.Minute}

func (c *Client) downloadAtomic(ctx context.Context, url, destPath, expectedSHA string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("create cache directory: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("build request for %s: %w", url, err)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = defaultFetchHTTPClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: unexpected HTTP status %d", url, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".solas-dl-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp download file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	limit := c.MaxBytes
	if limit <= 0 {
		limit = defaultMaxBytes
	}

	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limit+1))
	if copyErr != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("stream download %s: %w", url, copyErr)
	}
	if n > limit {
		_ = tmp.Close()
		return "", fmt.Errorf("download %s exceeded size limit of %d bytes", url, limit)
	}
	if n == 0 {
		_ = tmp.Close()
		return "", fmt.Errorf("download %s returned empty body", url)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && actual != expectedSHA {
		_ = tmp.Close()
		return "", fmt.Errorf("%w: %s got %s want %s", ErrChecksumMismatch, url, actual, expectedSHA)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync temp download: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp download: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return "", fmt.Errorf("chmod temp download: %w", err)
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return "", fmt.Errorf("commit cached file %s: %w", destPath, err)
	}
	cleanup = false
	return actual, nil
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
	return strings.ToLower(strings.TrimSpace(s))
}

func validateCacheFilename(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", fmt.Errorf("invalid artifact cache name %q", name)
	}
	if strings.ContainsAny(trimmed, `/\`) {
		return "", fmt.Errorf("artifact cache name %q must not contain path separators", name)
	}
	return trimmed, nil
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
	return writeFileAtomic(sidecarPath(path), []byte(digest+"\n"), 0o644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".solas-fetch-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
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
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
