package fetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

const (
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
	base, err := safeio.XDGCacheHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "solas"), nil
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
	base, err := safeio.XDGDataHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "solas", "shaders"), nil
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
		UserAgent: safeio.UserAgent,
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
	c.RemoveLegacyExtracted()

	lockPath := filepath.Join(c.CacheDir, ".locks", filepath.Base(cachedPath)+".lock")
	if unlock, lockErr := safeio.AcquireFileLock(lockPath); lockErr == nil {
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

// evictFreshDownload removes a newly downloaded artifact and its sidecar when validation
// or extraction fails, preventing cache poisoning while preserving user LocalPath files and
// (optionally) valid archives that only failed an arch mismatch.
func evictFreshDownload(res Result, spec ArtifactSpec, err error, keepOnArchMismatch bool) {
	if res.FromCache || strings.TrimSpace(spec.LocalPath) != "" {
		return
	}
	if keepOnArchMismatch && errors.Is(err, ErrArchMismatch) {
		return
	}
	_ = os.Remove(res.Path)
	_ = os.Remove(sidecarPath(res.Path))
}

func (c *Client) findCachedByKind(wantKind, version string) (string, bool) {
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(version), "v"))
	if want == "" || c.CacheDir == "" {
		return "", false
	}

	entries, err := os.ReadDir(c.CacheDir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".sha256") {
			continue
		}
		kind, ver := classifyCachedArtifact(name)
		if kind != wantKind {
			continue
		}
		got := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ver), "v"))
		if got == want {
			return filepath.Join(c.CacheDir, name), true
		}
	}
	return "", false
}
