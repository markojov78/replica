package service

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
	"time"
)

func TestThumbnailReservationConcurrency(t *testing.T) {
	s := newThumbnailScheduler(4, func() thumbnailMemory { return thumbnailMemory{total: 300 * thumbMiB, available: 240 * thumbMiB} })
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	first, err := s.reserve(ctx, 45*thumbMiB)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.reserve(ctx, 45*thumbMiB)
	if err != nil {
		t.Fatal("second parallel job:", err)
	}
	defer second()
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if _, err := s.reserve(short, 20*thumbMiB); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("reservation over aggregate budget returned %v", err)
	}
	first()
	next, err := s.reserve(ctx, 20*thumbMiB)
	if err != nil {
		t.Fatal(err)
	}
	next()
	if _, err := s.reserve(ctx, 101*thumbMiB); !errors.Is(err, errThumbnailTooLarge) {
		t.Fatal(err)
	}
}

func TestThumbnailPressureRecovery(t *testing.T) {
	calls := 0
	s := newThumbnailScheduler(2, func() thumbnailMemory {
		calls++
		if calls == 1 {
			return thumbnailMemory{total: 300 * thumbMiB, available: 10 * thumbMiB}
		}
		return thumbnailMemory{total: 300 * thumbMiB, available: 250 * thumbMiB}
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	release, err := s.reserve(ctx, 20*thumbMiB)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if calls < 2 {
		t.Fatal("generation admitted despite low headroom")
	}
}

func TestThumbnailBudgetFallbackAndCacheHit(t *testing.T) {
	s := newThumbnailServiceForTest(t)
	s.scheduler = newThumbnailScheduler(1, func() thumbnailMemory { return thumbnailMemory{total: 24 * thumbMiB, available: 20 * thumbMiB} })
	req := ThumbnailRequest{FileID: 1, FileVersion: 1, Size: 128, RelativeURI: "test.png"}
	for _, tc := range []struct {
		width int
		mime  string
	}{{600, ThumbnailContentTypeSVG}, {16, ThumbnailContentTypeJPEG}} {
		req.FileID++
		req.Source = &countingThumbnailSource{body: pngBytes(t, tc.width, tc.width)}
		result, err := s.GetOrCreateThumbnail(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		result.Release()
		if result.ContentType != tc.mime {
			t.Fatalf("width %d returned %s", tc.width, result.ContentType)
		}
	}
	finish, err := s.scheduler.start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	result, err := s.GetOrCreateThumbnail(ctx, req)
	if err != nil {
		t.Fatalf("cached JPEG waited for a worker: %v", err)
	}
	result.Release()
	req.FileID++
	if _, err := s.GetOrCreateThumbnail(ctx, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting generation returned %v", err)
	}
}

func TestThumbnailGIFReservesEveryFrame(t *testing.T) {
	palette := color.Palette{color.White, color.Black}
	frame := image.NewPaletted(image.Rect(0, 0, 64, 64), palette)
	data := encodeGIF(t, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{0, 0}})
	perFrame := int64(64*64 + 16*1024)
	if err := checkGIFFrames(data, 2*perFrame); err != nil {
		t.Fatal(err)
	}
	if err := checkGIFFrames(data, perFrame); !errors.Is(err, errThumbnailTooLarge) {
		t.Fatalf("second frame returned %v", err)
	}
}

func TestThumbnailPressureIsRetryable(t *testing.T) {
	s := newThumbnailServiceForTest(t)
	mem := thumbnailMemory{total: 300 * thumbMiB, available: thumbMiB}
	s.scheduler = newThumbnailScheduler(1, func() thumbnailMemory { return mem })
	req := ThumbnailRequest{FileID: 1, FileVersion: 1, Size: 128, RelativeURI: "test.png", Source: &countingThumbnailSource{body: pngBytes(t, 16, 16)}}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	if _, err := s.GetOrCreateThumbnail(ctx, req); !errors.Is(err, ErrThumbnailMemoryPressure) {
		t.Fatalf("persistent low memory returned %v", err)
	}
	mem.available = mem.total
	result, err := s.GetOrCreateThumbnail(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Release()
	if result.ContentType != ThumbnailContentTypeJPEG {
		t.Fatal(result.ContentType)
	}
}

func TestThumbnailDuplicateCancelsWhileQueued(t *testing.T) {
	s := newThumbnailServiceForTest(t)
	req := ThumbnailRequest{FileID: 1, FileVersion: 1, Size: 128, RelativeURI: "test.png"}
	unlock, err := s.cache.lockName(t.Context(), thumbnailFilename(req, ".jpg"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.GetOrCreateThumbnail(ctx, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("duplicate wait returned %v", err)
	}
}
