package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/phergul/solas/internal/safeio"
)

// Refresh queries all upstream GitHub APIs, the RenoDX wiki index, and EffectPackages.ini
// concurrently and updates catalog.json.
func (c *Client) Refresh(ctx context.Context) (Index, error) {
	return c.RefreshSources(ctx, SourceAll)
}

// RefreshSources queries only the selected upstream catalog sources concurrently and merges
// their results into catalog.json, preserving unselected sources, data, timestamps, and ETags.
func (c *Client) RefreshSources(ctx context.Context, sources SourceMask) (Index, error) {
	sources &= SourceAll
	if sources == 0 {
		return c.Load()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lockPath := c.CachePath + ".lock"
	unlock, lockErr := safeio.AcquireFileLock(lockPath)
	if lockErr == nil {
		defer unlock()
	} else {
		slog.Warn("failed to acquire catalog lock; continuing unlocked", "path", lockPath, "err", lockErr)
	}

	prev, _ := c.Load()
	now := time.Now().UTC()
	nextSources := maps.Clone(prev.Sources)
	if nextSources == nil {
		nextSources = make(map[string]SourceState, 7)
		if !prev.UpdatedAt.IsZero() {
			legacyState := SourceState{UpdatedAt: prev.UpdatedAt}
			if len(prev.ReShade) > 0 {
				nextSources[sourceReShade] = legacyState
			}
			if len(prev.OptiScaler) > 0 {
				nextSources[sourceOptiScaler] = legacyState
			}
			if len(prev.SpecialK) > 0 {
				nextSources[sourceSpecialK] = legacyState
			}
			if len(prev.RenoDX) > 0 {
				nextSources[sourceRenoDXMods] = legacyState
			}
			if len(prev.RenoDXAssets) > 0 {
				nextSources[sourceRenoDXAssets] = legacyState
			}
			if len(prev.Luma) > 0 {
				nextSources[sourceLuma] = legacyState
			}
			if len(prev.ShaderPacks) > 0 {
				nextSources[sourceShaderPacks] = legacyState
			}
		}
	}
	next := Index{
		UpdatedAt:    prev.UpdatedAt,
		Sources:      nextSources,
		ReShade:      prev.ReShade,
		OptiScaler:   prev.OptiScaler,
		SpecialK:     prev.SpecialK,
		RenoDX:       prev.RenoDX,
		RenoDXAssets: prev.RenoDXAssets,
		Luma:         prev.Luma,
		ShaderPacks:  prev.ShaderPacks,
	}

	etagFor := func(source string, hasData bool) string {
		if !hasData {
			return ""
		}
		return prev.Sources[source].ETag
	}

	type sourceTask struct {
		mask  SourceMask
		key   string
		label string
		run   func() (etag string, notMod bool, hasNewData bool, apply func(), err error)
	}

	allTasks := []sourceTask{
		{
			mask:  SourceReShade,
			key:   sourceReShade,
			label: "reshade releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchReShadeReleasesConditional(ctx, etagFor(sourceReShade, len(prev.ReShade) > 0))
				return etag, notMod, len(items) > 0, func() { next.ReShade = items }, err
			},
		},
		{
			mask:  SourceOptiScaler,
			key:   sourceOptiScaler,
			label: "optiscaler releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchOptiScalerReleasesConditional(ctx, etagFor(sourceOptiScaler, len(prev.OptiScaler) > 0))
				return etag, notMod, len(items) > 0, func() { next.OptiScaler = items }, err
			},
		},
		{
			mask:  SourceSpecialK,
			key:   sourceSpecialK,
			label: "specialk releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchSpecialKReleasesConditional(ctx, etagFor(sourceSpecialK, len(prev.SpecialK) > 0))
				return etag, notMod, len(items) > 0, func() { next.SpecialK = items }, err
			},
		},
		{
			mask:  SourceRenoDXMods,
			key:   sourceRenoDXMods,
			label: "renodx mods index",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchRenoDXModsConditional(ctx, etagFor(sourceRenoDXMods, len(prev.RenoDX) > 0))
				return etag, notMod, len(items) > 0, func() { next.RenoDX = items }, err
			},
		},
		{
			mask:  SourceRenoDXAssets,
			key:   sourceRenoDXAssets,
			label: "renodx snapshot assets",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchRenoDXSnapshotAssetsConditional(ctx, etagFor(sourceRenoDXAssets, len(prev.RenoDXAssets) > 0))
				return etag, notMod, len(items) > 0, func() { next.RenoDXAssets = items }, err
			},
		},
		{
			mask:  SourceLuma,
			key:   sourceLuma,
			label: "luma releases",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchLumaAssetsConditional(ctx, etagFor(sourceLuma, len(prev.Luma) > 0))
				return etag, notMod, len(items) > 0, func() { next.Luma = items }, err
			},
		},
		{
			mask:  SourceShaderPacks,
			key:   sourceShaderPacks,
			label: "reshade shader packs",
			run: func() (string, bool, bool, func(), error) {
				items, etag, notMod, err := c.fetchShaderPacksConditional(ctx, etagFor(sourceShaderPacks, len(prev.ShaderPacks) > 0))
				return etag, notMod, len(items) > 0, func() { next.ShaderPacks = items }, err
			},
		},
	}

	tasks := make([]sourceTask, 0, len(allTasks))
	for _, task := range allTasks {
		if sources&task.mask != 0 {
			tasks = append(tasks, task)
		}
	}

	type sourceResult struct {
		key        string
		label      string
		etag       string
		notMod     bool
		hasNewData bool
		apply      func()
		err        error
	}
	results := make([]sourceResult, len(tasks))
	if len(tasks) == 1 {
		task := tasks[0]
		etag, notMod, hasNewData, applyFn, err := task.run()
		results[0] = sourceResult{
			key:        task.key,
			label:      task.label,
			etag:       etag,
			notMod:     notMod,
			hasNewData: hasNewData,
			apply:      applyFn,
			err:        err,
		}
	} else {
		var wg sync.WaitGroup
		for i, task := range tasks {
			wg.Go(func() {
				etag, notMod, hasNewData, applyFn, err := task.run()
				results[i] = sourceResult{
					key:        task.key,
					label:      task.label,
					etag:       etag,
					notMod:     notMod,
					hasNewData: hasNewData,
					apply:      applyFn,
					err:        err,
				}
			})
		}
		wg.Wait()
	}

	var errs []error
	for _, r := range results {
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.label, r.err))
			continue
		}
		if r.notMod {
			next.Sources[r.key] = SourceState{UpdatedAt: now, ETag: r.etag}
			continue
		}
		if r.hasNewData {
			r.apply()
			next.Sources[r.key] = SourceState{UpdatedAt: now, ETag: r.etag}
		}
	}

	if len(errs) == len(tasks) {
		return prev, errors.Join(errs...)
	}

	next.UpdatedAt = now
	if saveErr := c.Save(next); saveErr != nil {
		errs = append(errs, saveErr)
	}
	return next, errors.Join(errs...)
}
