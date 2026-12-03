package service

import (
	"context"
	"errors"
	"image"
	"math"
	"runtime"
	"strconv"
	"sync"
	"time"
)

const (
	thumbMiB         = 1 << 20
	headerLimit      = thumbMiB
	videoReservation = 256 * thumbMiB
)

var errThumbnailTooLarge = errors.New("thumbnail exceeds generation budget")
var ErrThumbnailMemoryPressure = errors.New("insufficient memory available for thumbnail generation")

type thumbnailMemory struct{ total, available int64 }

type thumbnailScheduler struct {
	workers    chan struct{}
	mu         sync.Mutex
	reserved   int64
	measure    func() thumbnailMemory
	nextSample time.Time
	memory     thumbnailMemory
	changed    chan struct{}
}

func newThumbnailScheduler(workers int, measure func() thumbnailMemory) *thumbnailScheduler {
	return &thumbnailScheduler{workers: make(chan struct{}, workers), measure: measure, changed: make(chan struct{})}
}

var processThumbnails = newThumbnailScheduler(min(8, runtime.GOMAXPROCS(0)), systemThumbnailMemory)

// Bound open sources and header buffers even before the dimensions are known.
func (s *thumbnailScheduler) start(ctx context.Context) (func(), error) {
	select {
	case s.workers <- struct{}{}:
		return func() { <-s.workers }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *thumbnailScheduler) reserve(ctx context.Context, bytes int64) (func(), error) {
	var idleSince time.Time
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		now := time.Now()
		if !now.Before(s.nextSample) {
			s.memory = s.measure()
			s.nextSample = now.Add(200 * time.Millisecond)
		}
		budget := s.memory.total / 3
		if strconv.IntSize == 32 {
			// Physical RAM can exceed a 32-bit process's address space.
			budget = min(budget, 384*thumbMiB)
		}
		if bytes > budget {
			s.mu.Unlock()
			return nil, errThumbnailTooLarge
		}
		// Leave headroom for other storage work, Go GC and other services.
		// Subtract outstanding estimates even if some allocations already
		// appear in the live sample: newly admitted jobs may still be growing.
		headroom := s.memory.available - min(s.memory.total/8, 512*thumbMiB)
		if bytes <= min(budget, headroom)-s.reserved {
			s.reserved += bytes
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.reserved -= bytes
				close(s.changed)
				s.changed = make(chan struct{})
			}, nil
		}
		if s.reserved != 0 {
			idleSince = time.Time{}
		} else if idleSince.IsZero() {
			idleSince = now
		} else if now.Sub(idleSince) >= 3*time.Second {
			s.mu.Unlock()
			return nil, ErrThumbnailMemoryPressure
		}
		wait, delay := s.changed, time.Until(s.nextSample)
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		case <-time.After(delay):
		}
	}
}

// Work in int64 even on 32-bit nodes. Bounds also keep the scaler's
// intermediate dimensions representable on all supported platforms.
func imageReservation(cfg image.Config, size int, format string, encoded int64) int64 {
	w, h := int64(cfg.Width), int64(cfg.Height)
	if w <= 0 || h <= 0 || w > math.MaxInt32/h || encoded > math.MaxInt32 {
		return math.MaxInt64
	}
	pixels := w * h
	// Decoder, orientation, flattening and output canvases; CatmullRom
	// keeps a float64 RGBA intermediate across one source dimension.
	bytes := 4*thumbMiB + 20*pixels + 128*(w+h)
	if w > int64(size) || h > int64(size) {
		bytes += 32 * min(pixels, max(w, h)*min(int64(size), max(w, h)))
	}
	switch format {
	case "gif":
		bytes += gifFrameBudget(pixels) + 4*encoded
	case "webp":
		bytes += 4 * encoded
	}
	return bytes
}

func gifFrameBudget(pixels int64) int64 { return 8*thumbMiB + 2*pixels }
