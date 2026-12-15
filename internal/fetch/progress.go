package fetch

import (
	"context"
	"io"
	"strings"
	"time"
)

const progressMinInterval = 65 * time.Millisecond

// Progress describes stage and transfer progress for long-running fetch or apply operations.
type Progress struct {
	Stage         string
	Current       int64
	Total         int64
	Indeterminate bool
}

// ProgressFunc receives progress snapshots from background operations.
type ProgressFunc func(Progress)

type (
	progressCtxKey       struct{}
	progressPrefixCtxKey struct{}
)

// WithProgress attaches fn to ctx so nested fetch and apply operations can report progress.
func WithProgress(ctx context.Context, fn ProgressFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressCtxKey{}, fn)
}

// WithProgressPrefix attaches a stage prefix (for example, "Updating shaders (2/5)") to ctx.
func WithProgressPrefix(ctx context.Context, prefix string) context.Context {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return ctx
	}
	return context.WithValue(ctx, progressPrefixCtxKey{}, prefix)
}

// ReportProgress delivers p to any ProgressFunc attached to ctx, prepending any active prefix.
func ReportProgress(ctx context.Context, p Progress) {
	if ctx == nil {
		return
	}
	fn, ok := ctx.Value(progressCtxKey{}).(ProgressFunc)
	if !ok || fn == nil {
		return
	}
	if prefix, ok := ctx.Value(progressPrefixCtxKey{}).(string); ok && prefix != "" {
		if p.Stage != "" {
			p.Stage = prefix + ": " + p.Stage
		} else {
			p.Stage = prefix
		}
	}
	fn(p)
}

type progressReader struct {
	ctx         context.Context
	reader      io.Reader
	stage       string
	total       int64
	read        int64
	lastEmitted int64
	lastTime    time.Time
}

func newProgressReader(ctx context.Context, r io.Reader, stage string, total int64) *progressReader {
	pr := &progressReader{
		ctx:    ctx,
		reader: r,
		stage:  stage,
		total:  total,
	}
	ReportProgress(ctx, Progress{
		Stage:         stage,
		Current:       0,
		Total:         total,
		Indeterminate: total <= 0,
	})
	pr.lastTime = time.Now()
	return pr
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.reader.Read(buf)
	if n > 0 {
		p.read += int64(n)
		now := time.Now()
		if now.Sub(p.lastTime) >= progressMinInterval {
			p.emit(now)
		}
	}
	if err == io.EOF && p.read != p.lastEmitted {
		p.emit(time.Now())
	}
	return n, err
}

func (p *progressReader) emit(now time.Time) {
	p.lastTime = now
	p.lastEmitted = p.read
	ReportProgress(p.ctx, Progress{
		Stage:         p.stage,
		Current:       p.read,
		Total:         p.total,
		Indeterminate: p.total <= 0,
	})
}
