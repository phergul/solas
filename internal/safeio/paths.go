package safeio

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"syscall"
)

// ErrInvalidAppID indicates a malformed or empty Steam AppID.
var ErrInvalidAppID = errors.New("invalid app ID")

// ValidateAppID validates and trims a Steam AppID or config key, allowing only ASCII alphanumeric, '-', and '_'.
func ValidateAppID(appID string) (string, error) {
	id := strings.TrimSpace(appID)
	if id == "" {
		return "", fmt.Errorf("%w: must not be empty", ErrInvalidAppID)
	}
	for i := range len(id) {
		c := id[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isAlphaNum && c != '-' && c != '_' {
			return "", fmt.Errorf("%w %q", ErrInvalidAppID, appID)
		}
	}
	return id, nil
}

// NormalizeRelPath validates and canonicalizes a slash-separated relative path
// (such as a target executable override), returning "" if invalid or unsafe.
func NormalizeRelPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for i := range len(s) {
		c := s[i]
		if c == '\\' || c < 0x20 || c == 0x7f {
			return ""
		}
	}
	if strings.HasPrefix(s, "/") {
		return ""
	}
	for seg := range strings.SplitSeq(s, "/") {
		if seg == ".." {
			return ""
		}
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

// IsValidFilename reports whether name is a safe single base filename with no path
// separators, traversal segments, or control characters.
func IsValidFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	for i := range len(name) {
		c := name[i]
		if c == '/' || c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// CheckExecutable verifies that filePath exists, is not a directory, and is executable by the current user.
func CheckExecutable(filePath string) error {
	fi, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return syscall.EISDIR
	}
	return syscall.Access(filePath, 0x1)
}

// IsExecutableFile reports whether filePath exists, is not a directory, and is executable by the current user.
func IsExecutableFile(filePath string) bool {
	return CheckExecutable(filePath) == nil
}
