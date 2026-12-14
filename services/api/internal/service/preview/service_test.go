package preview

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/officeconvert"
)

type fakeStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	gets    int
	puts    int
}

func newFakeStore() *fakeStore { return &fakeStore{objects: map[string][]byte{}} }

func (s *fakeStore) GetObject(_ context.Context, _, key string, _ int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	data, ok := s.objects[key]
	if !ok {
		return nil, errors.New("storage: get object: NoSuchKey")
	}
	return data, nil
}

func (s *fakeStore) PutObject(_ context.Context, _, key, _ string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	s.objects[key] = data
	return nil
}

type fakeConverter struct {
	calls int32
	delay time.Duration
	err   error
}

func (c *fakeConverter) Supports(fileName, contentType string) bool {
	return officeconvert.Supports(fileName, contentType)
}

func (c *fakeConverter) Convert(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	atomic.AddInt32(&c.calls, 1)
	if c.delay > 0 {
		select {
		case <-time.After(c.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	return []byte("%PDF-1.7 rendered"), nil
}

func TestPDFConvertsOnceThenServesTheCache(t *testing.T) {
	store := newFakeStore()
	conv := &fakeConverter{}
	svc := New(store, "bucket", conv, nil)
	fileID := uuid.New()
	var loads int32
	load := func(context.Context) ([]byte, error) {
		atomic.AddInt32(&loads, 1)
		return []byte("docx"), nil
	}

	first, err := svc.PDF(context.Background(), fileID, "report.docx", "", load)
	if err != nil {
		t.Fatalf("first PDF: %v", err)
	}
	second, err := svc.PDF(context.Background(), fileID, "report.docx", "", load)
	if err != nil {
		t.Fatalf("second PDF: %v", err)
	}

	if string(first) != string(second) {
		t.Fatalf("cached PDF %q differs from the first %q", second, first)
	}
	if got := atomic.LoadInt32(&conv.calls); got != 1 {
		t.Fatalf("conversions = %d, want 1 (the second view must hit the cache)", got)
	}
	if got := atomic.LoadInt32(&loads); got != 1 {
		t.Fatalf("source reads = %d, want 1", got)
	}
	if store.puts != 1 {
		t.Fatalf("cache writes = %d, want 1", store.puts)
	}
}

func TestPDFSharesOneConversionAcrossConcurrentViewers(t *testing.T) {
	store := newFakeStore()
	conv := &fakeConverter{delay: 200 * time.Millisecond}
	svc := New(store, "bucket", conv, nil)
	fileID := uuid.New()

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.PDF(context.Background(), fileID, "report.xlsx", "", func(context.Context) ([]byte, error) {
				return []byte("xlsx"), nil
			}); err != nil {
				t.Errorf("concurrent PDF: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&conv.calls); got != 1 {
		t.Fatalf("conversions = %d, want 1 shared conversion", got)
	}
}

func TestPDFReportsWhyItCannotRender(t *testing.T) {
	svc := New(newFakeStore(), "bucket", &fakeConverter{}, nil)
	notOffice := func(context.Context) ([]byte, error) { return []byte("png"), nil }

	if _, err := svc.PDF(context.Background(), uuid.New(), "chart.png", "image/png", notOffice); !errors.Is(err, officeconvert.ErrUnsupportedFormat) {
		t.Fatalf("png: got %v, want ErrUnsupportedFormat", err)
	}

	boom := errors.New("libreoffice crashed")
	failing := New(newFakeStore(), "bucket", &fakeConverter{err: boom}, nil)
	if _, err := failing.PDF(context.Background(), uuid.New(), "report.docx", "", func(context.Context) ([]byte, error) {
		return []byte("docx"), nil
	}); !errors.Is(err, boom) {
		t.Fatalf("converter failure: got %v, want the converter's error", err)
	}

	var disabled *Service
	if _, err := disabled.PDF(context.Background(), uuid.New(), "report.docx", "", notOffice); !errors.Is(err, officeconvert.ErrUnavailable) {
		t.Fatalf("nil service: got %v, want ErrUnavailable", err)
	}
	if disabled.Enabled() {
		t.Fatal("nil service reports itself enabled")
	}
}

// TestPDFStillAnswersWhenTheCacheCannotBeWritten keeps the preview working
// when the object store rejects the cache write: the reader asked for a
// document, not for a cache entry.
func TestPDFStillAnswersWhenTheCacheCannotBeWritten(t *testing.T) {
	store := &failingPutStore{newFakeStore()}
	svc := New(store, "bucket", &fakeConverter{}, nil)

	pdf, err := svc.PDF(context.Background(), uuid.New(), "report.pptx", "", func(context.Context) ([]byte, error) {
		return []byte("pptx"), nil
	})
	if err != nil {
		t.Fatalf("PDF: %v", err)
	}
	if string(pdf) != "%PDF-1.7 rendered" {
		t.Fatalf("PDF = %q", pdf)
	}
}

type failingPutStore struct{ *fakeStore }

func (s *failingPutStore) PutObject(context.Context, string, string, string, []byte) error {
	return fmt.Errorf("storage: put object: access denied")
}
