package ui

import (
	"context"
	"runtime"

	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"golang.org/x/sync/errgroup"
)

type capsuleDecodeJob struct {
	appID string
	path  string
}

type capsuleDecodeResult struct {
	gen   uint64
	appID string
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
					appID: job.appID,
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
		if res.gen != curGen {
			continue
		}
		cached, hit := s.capsules.get(res.path)
		if !hit {
			if tex := buildTexture(res.img); tex != nil {
				cached = cachedTexture{texture: tex}
			} else {
				cached = cachedTexture{failed: true}
			}
			s.capsules.put(res.path, cached)
		}

		rw := s.boundByAppID[res.appID]
		if rw == nil || rw.pic == nil || rw.capsule != res.path {
			continue
		}
		if cached.texture != nil {
			rw.fallbackIcon.SetVisible(false)
			rw.pic.SetVisible(true)
			rw.pic.SetPaintable(cached.texture)
		} else {
			rw.pic.SetPaintable((*gdk.PaintableBase)(nil))
			rw.pic.SetVisible(false)
			rw.fallbackIcon.SetVisible(true)
		}
	}
}
