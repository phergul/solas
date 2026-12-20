package fetch

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/phergul/solas/internal/safeio"
)

func detectCommonZipRoot(files []*zip.File) string {
	var root string
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := sanitizeZipEntryPath(f.Name)
		if !ok || clean == "" {
			continue
		}
		first, _, hasSlash := strings.Cut(clean, "/")
		if !hasSlash || first == "" {
			return ""
		}
		if root == "" {
			root = first + "/"
		} else if root != first+"/" {
			return ""
		}
	}
	return root
}

func zipHasShaderDirs(files []*zip.File, wrapperPrefix string) bool {
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := sanitizeZipEntryPath(f.Name)
		if !ok {
			continue
		}
		rel := strings.TrimPrefix(clean, wrapperPrefix)
		if _, _, matched := classifyExplicitShaderEntry(rel); matched {
			return true
		}
	}
	return false
}

func classifyShaderEntry(rel string, hasExplicitLayout bool) (kind, subRel string, ok bool) {
	if kind, subRel, ok := classifyExplicitShaderEntry(rel); ok {
		return kind, subRel, true
	}
	if hasExplicitLayout {
		return "", "", false
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".fx", ".fxh":
		return "Shaders", rel, true
	case ".png", ".jpg", ".jpeg", ".dds", ".bmp", ".tga":
		return "Textures", rel, true
	default:
		return "", "", false
	}
}

func classifyExplicitShaderEntry(rel string) (kind, subRel string, ok bool) {
	rest := rel
	for {
		seg, after, hasSlash := strings.Cut(rest, "/")
		if !hasSlash {
			return "", "", false
		}
		if after != "" {
			if strings.EqualFold(seg, "shaders") {
				return "Shaders", after, true
			}
			if strings.EqualFold(seg, "textures") {
				return "Textures", after, true
			}
		}
		rest = after
	}
}

func sanitizeZipEntryPath(raw string) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if norm == "" || strings.HasPrefix(norm, "/") {
		return "", false
	}
	// Reject Windows drive letters like C:/...
	if len(norm) >= 2 && norm[1] == ':' {
		return "", false
	}
	for seg := range strings.SplitSeq(norm, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}

func hasHiddenSegment(rel string) bool {
	for seg := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

type safeDirChecker struct {
	cleanBase      string
	realBase       string
	baseNotExist   bool
	baseEvalFailed bool
}

func newSafeDirChecker(baseDir string) safeDirChecker {
	cleanBase := filepath.Clean(baseDir)
	realBase, err := filepath.EvalSymlinks(cleanBase)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return safeDirChecker{cleanBase: cleanBase, baseNotExist: true}
		}
		return safeDirChecker{cleanBase: cleanBase, baseEvalFailed: true}
	}
	return safeDirChecker{
		cleanBase: cleanBase,
		realBase:  filepath.Clean(realBase),
	}
}

func (c safeDirChecker) isSafe(relSlash string) bool {
	full := filepath.Clean(filepath.Join(c.cleanBase, filepath.FromSlash(relSlash)))
	rel, err := filepath.Rel(c.cleanBase, full)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	if c.baseNotExist {
		return true
	}
	if c.baseEvalFailed {
		return false
	}

	// Walk up from full to find the deepest existing path component and evaluate symlinks there.
	checkPath := full
	for {
		if _, statErr := os.Lstat(checkPath); statErr == nil {
			realCheck, evalErr := filepath.EvalSymlinks(checkPath)
			if evalErr != nil {
				return false
			}
			realRel, relErr := filepath.Rel(c.realBase, filepath.Clean(realCheck))
			if relErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(os.PathSeparator)) {
				return false
			}
			break
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath || parent == c.cleanBase {
			break
		}
		checkPath = parent
	}
	return true
}

func isSafeUnderDir(baseDir, relSlash string) bool {
	return newSafeDirChecker(baseDir).isSafe(relSlash)
}

func toLowerNameSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			out[trimmed] = true
		}
	}
	return out
}

func writeFileStreamAtomic(r io.Reader, destPath string, limit int64) (int64, error) {
	_, n, err := safeio.WriteReaderAtomicLimit(destPath, r, 0o644, limit)
	return n, err
}

func pruneEmptyParents(dir string, stopAt ...string) {
	cur := filepath.Clean(dir)
	for {
		for _, stop := range stopAt {
			if cur == filepath.Clean(stop) {
				return
			}
		}
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return
		}
		cur = parent
	}
}
