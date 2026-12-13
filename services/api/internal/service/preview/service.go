// Package preview renders documents a browser cannot display (Office files)
// to PDF for the in-app preview dialog and caches the result in the object
// store.
//
// The cache is keyed by the file id, not by name or timestamp: a file's bytes
// never change after upload, so a cached PDF never goes stale and nothing has
// to invalidate it. Deleting the file leaves its cached PDF behind, which is
// harmless — the attachment rows are what gate access.
package preview

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/officeconvert"
)

// Store is the object-store subset the cache needs; storage.Client satisfies
// it.
type Store interface {
	GetObject(ctx context.Context, bucket, key string, maxBytes int64) ([]byte, error)
	PutObject(ctx context.Context, bucket, key, contentType string, data []byte) error
}

// Converter renders a document to PDF; officeconvert.Converter satisfies it.
type Converter interface {
	Supports(fileName, contentType string) bool
	Convert(ctx context.Context, fileName string, data []byte) ([]byte, error)
}

// Loader reads the original document's bytes. Called only on a cache miss.
type Loader func(ctx context.Context) ([]byte, error)

const (
	// cachePrefix namespaces rendered PDFs inside the attachments bucket.
	cachePrefix = "previews/office/"
	// maxCachedPDFBytes bounds a cached read. LibreOffice output for a
	// document under the input ceiling stays well below this.
	maxCachedPDFBytes = 64 << 20
)

// Service produces and caches PDF previews.
type Service struct {
	store  Store
	bucket string
	conv   Converter
	log    *slog.Logger
	group  singleflight.Group
}

// New returns a Service. A nil converter disables it: PDF() then answers
// ErrUnavailable and callers fall back to a plain download.
func New(store Store, bucket string, conv Converter, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: store, bucket: bucket, conv: conv, log: log}
}

// Enabled reports whether previews can be produced at all.
func (s *Service) Enabled() bool {
	return s != nil && s.conv != nil && s.store != nil
}

// Supports reports whether the file is a document this service renders.
func (s *Service) Supports(fileName, contentType string) bool {
	return s != nil && s.conv != nil && s.conv.Supports(fileName, contentType)
}

// PDF returns the document's PDF rendering, converting it on first use.
// Concurrent requests for the same file share one conversion.
func (s *Service) PDF(ctx context.Context, fileID uuid.UUID, fileName, contentType string, load Loader) ([]byte, error) {
	if !s.Enabled() {
		return nil, officeconvert.ErrUnavailable
	}
	if fileID == uuid.Nil || load == nil {
		return nil, fmt.Errorf("%w: missing attachment identity", officeconvert.ErrConversionFailed)
	}
	if !s.conv.Supports(fileName, contentType) {
		return nil, officeconvert.ErrUnsupportedFormat
	}
	key := cachePrefix + fileID.String() + ".pdf"
	if pdf, ok := s.cached(ctx, key); ok {
		return pdf, nil
	}

	// The conversion is shared, so it must outlive the request that started
	// it: another viewer may be waiting on the same flight, and a client
	// disconnecting mid-conversion should not fail everyone else's preview.
	// The converter enforces its own deadline on the detached context.
	convertCtx := context.WithoutCancel(ctx)
	result := s.group.DoChan(key, func() (any, error) {
		if pdf, ok := s.cached(convertCtx, key); ok {
			return pdf, nil
		}
		data, err := load(convertCtx)
		if err != nil {
			return nil, err
		}
		pdf, err := s.conv.Convert(convertCtx, fileName, data)
		if err != nil {
			return nil, err
		}
		// Best effort: a failed cache write must not fail the preview the
		// caller is waiting for.
		if putErr := s.store.PutObject(convertCtx, s.bucket, key, "application/pdf", pdf); putErr != nil {
			s.log.Warn("preview: failed to cache rendered PDF", "file_id", fileID, "error", putErr)
		}
		return pdf, nil
	})

	select {
	case res := <-result:
		if res.Err != nil {
			return nil, res.Err
		}
		pdf, ok := res.Val.([]byte)
		if !ok {
			return nil, fmt.Errorf("%w: unexpected conversion result", officeconvert.ErrConversionFailed)
		}
		return pdf, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// cached returns the rendered PDF when the object store already has it. A miss
// and a store error are treated the same on purpose: the "no such object"
// error is the normal first-view path, and converting again is cheaper than
// failing a preview because the cache could not be read.
func (s *Service) cached(ctx context.Context, key string) ([]byte, bool) {
	pdf, err := s.store.GetObject(ctx, s.bucket, key, maxCachedPDFBytes)
	if err != nil {
		return nil, false
	}
	if len(pdf) == 0 {
		return nil, false
	}
	return pdf, true
}
