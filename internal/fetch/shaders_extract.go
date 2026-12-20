package fetch

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/catalog"
)

func (s *ShaderStore) extractShaderZipAtomic(ctx context.Context, zipPath string, pack catalog.ShaderPack) (files []string, rollback func(), cleanup func(), err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w: open zip: %w", ErrInvalidShaderArchive, err)
	}
	defer zr.Close()

	wrapperPrefix := detectCommonZipRoot(zr.File)
	hasExplicitLayout := zipHasShaderDirs(zr.File, wrapperPrefix)
	safeCheck := newSafeDirChecker(s.Dir)

	allowFX := toLowerNameSet(pack.EffectFiles)
	denyFX := toLowerNameSet(pack.DenyEffectFiles)
	shaderSubdir := catalog.NormalizeShaderSubdir(pack.InstallPath, "shaders")
	textureSubdir := catalog.NormalizeShaderSubdir(pack.TextureInstallPath, "textures")

	type plannedExtract struct {
		file    *zip.File
		relPath string // slash-normalized path under s.Dir (e.g. Shaders/SweetFX/SMAA.fx)
	}

	var planned []plannedExtract
	seenTargets := make(map[string]bool)

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, nil, nil, fmt.Errorf("%w: archive contains disallowed symlink %q", ErrInvalidShaderArchive, f.Name)
		}

		cleanEntry, ok := sanitizeZipEntryPath(f.Name)
		if !ok {
			return nil, nil, nil, fmt.Errorf("%w: unsafe archive entry path %q", ErrInvalidShaderArchive, f.Name)
		}

		rel := cleanEntry
		if wrapperPrefix != "" {
			rel = strings.TrimPrefix(rel, wrapperPrefix)
		}
		if rel == "" || hasHiddenSegment(rel) {
			continue
		}

		kind, subRel, matched := classifyShaderEntry(rel, hasExplicitLayout)
		if !matched {
			continue
		}

		if kind == "Shaders" && strings.EqualFold(path.Ext(subRel), ".fx") {
			baseLower := strings.ToLower(path.Base(subRel))
			subLower := strings.ToLower(subRel)
			if len(allowFX) > 0 && !allowFX[baseLower] && !allowFX[subLower] {
				continue
			}
			if denyFX[baseLower] || denyFX[subLower] {
				continue
			}
		}

		var targetRel string
		switch kind {
		case "Shaders":
			if shaderSubdir != "" {
				targetRel = path.Join("Shaders", shaderSubdir, subRel)
			} else {
				targetRel = path.Join("Shaders", subRel)
			}
		case "Textures":
			if textureSubdir != "" {
				targetRel = path.Join("Textures", textureSubdir, subRel)
			} else {
				targetRel = path.Join("Textures", subRel)
			}
		default:
			continue
		}

		if !safeCheck.isSafe(targetRel) {
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, targetRel)
		}

		if seenTargets[targetRel] {
			continue
		}
		seenTargets[targetRel] = true

		planned = append(planned, plannedExtract{file: f, relPath: targetRel})
		if len(planned) > maxShaderExtractFiles {
			return nil, nil, nil, fmt.Errorf("%w: archive exceeds file limit of %d", ErrInvalidShaderArchive, maxShaderExtractFiles)
		}
	}

	if len(planned) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: no shader or texture files found in archive for %s", ErrInvalidShaderArchive, pack.Name)
	}

	// Stage all extracted files in a temporary directory first so any mid-archive error
	// or size-limit breach leaves s.Dir completely untouched.
	stageDir, err := os.MkdirTemp(s.Dir, ".solas-stage-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create shader staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var totalWritten int64
	for _, item := range planned {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, nil, ctxErr
		}
		stagePath := filepath.Join(stageDir, filepath.FromSlash(item.relPath))
		rc, openErr := item.file.Open()
		if openErr != nil {
			return nil, nil, nil, fmt.Errorf("read %s from archive: %w", item.file.Name, openErr)
		}
		n, writeErr := writeFileStreamAtomic(rc, stagePath, maxShaderFileBytes)
		_ = rc.Close()
		if writeErr != nil {
			return nil, nil, nil, fmt.Errorf("extract %s: %w", item.relPath, writeErr)
		}
		totalWritten += n
		if totalWritten > maxShaderTotalExtractBytes {
			return nil, nil, nil, fmt.Errorf("%w: extracted size exceeded %d bytes", ErrInvalidShaderArchive, maxShaderTotalExtractBytes)
		}
	}

	// Commit staged files into s.Dir while backing up any pre-existing files so we can
	// roll back on rename or manifest persistence failure.
	backupDir, err := os.MkdirTemp(s.Dir, ".solas-backup-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create shader backup directory: %w", err)
	}

	type committedEntry struct {
		relPath    string
		destPath   string
		backupPath string // non-empty if destPath previously existed
	}
	committed := make([]committedEntry, 0, len(planned))
	shadersRoot := filepath.Clean(filepath.Join(s.Dir, "Shaders"))
	texturesRoot := filepath.Clean(filepath.Join(s.Dir, "Textures"))

	rollbackFn := func() {
		for _, c := range slices.Backward(committed) {
			if c.backupPath != "" {
				_ = os.Rename(c.backupPath, c.destPath)
			} else {
				_ = os.Remove(c.destPath)
				pruneEmptyParents(filepath.Dir(c.destPath), shadersRoot, texturesRoot)
			}
		}
	}
	cleanupFn := func() {
		_ = os.RemoveAll(backupDir)
	}

	extracted := make([]string, 0, len(planned))
	for _, item := range planned {
		if !safeCheck.isSafe(item.relPath) {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, item.relPath)
		}
		stagePath := filepath.Join(stageDir, filepath.FromSlash(item.relPath))
		destPath := filepath.Join(s.Dir, filepath.FromSlash(item.relPath))
		if mkErr := os.MkdirAll(filepath.Dir(destPath), 0o755); mkErr != nil {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("create directory for %s: %w", item.relPath, mkErr)
		}
		// Re-verify symlinks after MkdirAll.
		if !safeCheck.isSafe(item.relPath) {
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("%w: resolved path escapes shaders directory: %q", ErrInvalidShaderArchive, item.relPath)
		}

		var backupPath string
		if fi, statErr := os.Lstat(destPath); statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("%w: refusing to overwrite symlink at %q", ErrInvalidShaderArchive, item.relPath)
			}
			backupPath = filepath.Join(backupDir, filepath.FromSlash(item.relPath))
			if mkErr := os.MkdirAll(filepath.Dir(backupPath), 0o755); mkErr != nil {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("create backup directory for %s: %w", item.relPath, mkErr)
			}
			if renErr := os.Rename(destPath, backupPath); renErr != nil {
				rollbackFn()
				cleanupFn()
				return nil, nil, nil, fmt.Errorf("backup existing %s: %w", item.relPath, renErr)
			}
		}
		if renErr := os.Rename(stagePath, destPath); renErr != nil {
			if backupPath != "" {
				_ = os.Rename(backupPath, destPath)
			}
			rollbackFn()
			cleanupFn()
			return nil, nil, nil, fmt.Errorf("commit %s: %w", item.relPath, renErr)
		}
		committed = append(committed, committedEntry{
			relPath:    item.relPath,
			destPath:   destPath,
			backupPath: backupPath,
		})
		extracted = append(extracted, item.relPath)
	}

	slices.Sort(extracted)
	return extracted, rollbackFn, cleanupFn, nil
}
