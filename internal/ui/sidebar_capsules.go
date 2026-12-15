package ui

import (
	"context"
	"runtime"

	"codeberg.org/puregotk/puregotk/v4/glib"
	"golang.org/x/sync/errgroup"
)

type capsuleDecodeJob struct {
	index int
	path  string
}

type capsuleDecodeResult struct {
	gen   uint64
	index int
	path  string
	img   decodedRGBA
}

func (s *Sidebar) startCapsuleDecode(jobs []capsuleDecodeJob) {
	if len(jobs) == 0 {
		return
	}

	baseCtx := s.appCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	s.thumbMu.Lock()
	s.thumbGen++
	gen := s.thumbGen
	ctx, cancel := context.WithCancel(baseCtx)
	s.thumbCancel = cancel
	s.thumbMu.Unlock()

	go func() {
		defer cancel()
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(min(max(runtime.NumCPU(), 2), 4))

		for _, job := range jobs {
			g.Go(func() error {
				if gctx.Err() != nil {
					return nil
				}
				img := decodeScaledCapsule(job.path, capsuleThumbTargetW, capsuleThumbTargetH)
				if gctx.Err() != nil {
					return nil
				}
				s.thumbMu.Lock()
				if gen != s.thumbGen {
					s.thumbMu.Unlock()
					return nil
				}
				s.thumbPending = append(s.thumbPending, capsuleDecodeResult{
					gen:   gen,
					index: job.index,
					path:  job.path,
					img:   img,
				})
				schedule := !s.thumbIdle
				s.thumbIdle = true
				s.thumbMu.Unlock()
				if schedule {
					glib.IdleAdd(&s.onThumbReady, 0)
				}
				return nil
			})
		}
		_ = g.Wait()
	}()
}

func (s *Sidebar) applyPendingCapsules() {
	s.thumbMu.Lock()
	batch := s.thumbPending
	s.thumbPending = nil
	s.thumbIdle = false
	curGen := s.thumbGen
	s.thumbMu.Unlock()

	for _, res := range batch {
		if res.gen != curGen || res.index < 0 || res.index >= len(s.rows) {
			continue
		}
		item := s.rows[res.index]
		if item.pic == nil || item.capsule != res.path {
			continue
		}
		if cached, ok := s.capsules.get(res.path); ok {
			if cached.texture != nil {
				item.pic.SetPaintable(cached.texture)
			} else {
				item.pic.SetFilename(res.path)
			}
			continue
		}
		if tex := buildMemoryTexture(res.img); tex != nil {
			s.capsules.put(res.path, cachedTexture{texture: tex})
			item.pic.SetPaintable(tex)
		} else {
			s.capsules.put(res.path, cachedTexture{})
			item.pic.SetFilename(res.path)
		}
	}
}
