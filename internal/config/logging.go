package config

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultLogMaxBytes is the size threshold at which solas.log rotates to solas.log.1 on startup.
	DefaultLogMaxBytes = 2 << 20 // 2 MiB
)

// LogOptions configures Solas structured logging via log/slog.
type LogOptions struct {
	// Path overrides the default XDG state log path (~/.local/state/solas/solas.log).
	Path string
	// MaxBytes sets the rotation threshold on open (defaults to DefaultLogMaxBytes).
	MaxBytes int64
	// Debug enables debug-level logging (also enabled when SOLAS_DEBUG=1).
	Debug bool
	// MirrorStderr mirrors logs to os.Stderr (at Warn+ normally, or Debug+ when Debug is set).
	MirrorStderr bool
}

// DefaultStateDir returns ~/.local/state/solas (respecting XDG_STATE_HOME).
func DefaultStateDir() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "solas"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "solas"), nil
}

// DefaultLogPath returns ~/.local/state/solas/solas.log (respecting XDG_STATE_HOME).
func DefaultLogPath() (string, error) {
	dir, err := DefaultStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "solas.log"), nil
}

// InitLogging opens the persistent log file (rotating once if larger than MaxBytes),
// installs a log/slog default logger, and returns the resolved log path and a cleanup function.
func InitLogging(opts LogOptions) (string, func(), error) {
	logPath := strings.TrimSpace(opts.Path)
	if logPath == "" {
		var err error
		logPath, err = DefaultLogPath()
		if err != nil {
			return "", func() {}, err
		}
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultLogMaxBytes
	}

	debug := opts.Debug || strings.TrimSpace(os.Getenv("SOLAS_DEBUG")) == "1"

	prev := slog.Default()
	f, err := openLogFile(logPath, maxBytes)
	if err != nil {
		cleanup := func() {}
		if opts.MirrorStderr {
			stderrLevel := slog.LevelWarn
			if debug {
				stderrLevel = slog.LevelDebug
			}
			slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: stderrLevel})))
			cleanup = func() { slog.SetDefault(prev) }
		}
		return logPath, cleanup, err
	}

	fileLevel := slog.LevelInfo
	if debug {
		fileLevel = slog.LevelDebug
	}
	fileHandler := slog.NewTextHandler(f, &slog.HandlerOptions{Level: fileLevel})

	var handler slog.Handler = fileHandler
	if opts.MirrorStderr {
		stderrLevel := slog.LevelWarn
		if debug {
			stderrLevel = slog.LevelDebug
		}
		stderrHandler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: stderrLevel})
		handler = slog.NewMultiHandler(fileHandler, stderrHandler)
	}

	slog.SetDefault(slog.New(handler))

	cleanup := func() {
		slog.SetDefault(prev)
		_ = f.Close()
	}
	return logPath, cleanup, nil
}

// DiscardLogging installs a silent slog logger (used for side-effect-free smoke mode).
func DiscardLogging() {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func openLogFile(path string, maxBytes int64) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log directory %s: %w", dir, err)
	}

	if fi, err := os.Stat(path); err == nil && !fi.IsDir() && fi.Size() >= maxBytes {
		_ = os.Rename(path, path+".1")
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file %s: %w", path, err)
	}
	return f, nil
}
