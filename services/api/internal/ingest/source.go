package ingest

// Non-upload sources (task 4.6): a project document and a web page. Both are
// read from somewhere else and reduced to text before they reach this package,
// so ingestion only has to store that text and put the row on the queue. Every
// later step — parse, chunk, embed, replace — is the path an upload already
// takes; that is the point of normalising both sources to text here instead of
// teaching the worker two more source types.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// sourceMIME is what every mirrored source is stored as: Markdown, because
// that is what a project document's plain text and a page's extracted text are
// — one block per line, with the block boundaries the chunker keys on.
const sourceMIME = "text/markdown"

// SourceInput is one project document or web page, already reduced to text.
type SourceInput struct {
	KBID       uuid.UUID
	SourceType knowledgedom.SourceType
	// SourceRef is the project document id or the normalised URL; it is the
	// key a re-ingest finds the existing row by.
	SourceRef string
	// SourceName is the human name shown in the documents table. It is the
	// page's title or the project document's title, not a URL.
	SourceName string
	// SourceURL is the address a web source was read from (empty for a
	// project document).
	SourceURL string
	// Text is the source's plain text.
	Text    string
	AddedBy *uuid.UUID
}

// AddSource queues a mirrored source. The bool reports whether new work was
// scheduled: false means the base already holds this exact text, which is the
// normal answer on the periodic passes that follow the first one.
//
// A source whose previous ingest failed is re-queued rather than left failed:
// re-running the mirror is how a transient embedding outage heals without
// anyone pressing "re-process".
func (p *Pipeline) AddSource(ctx context.Context, in SourceInput) (*knowledgedom.Document, bool, error) {
	switch in.SourceType {
	case knowledgedom.SourceProjectDoc, knowledgedom.SourceWeb:
	default:
		return nil, false, fmt.Errorf("ingest: %q is not a mirrored source type", in.SourceType)
	}
	ref := strings.TrimSpace(in.SourceRef)
	if ref == "" {
		return nil, false, fmt.Errorf("ingest: a %s source needs a source reference", in.SourceType)
	}
	text := strings.TrimSpace(in.Text)
	switch {
	case text == "":
		return nil, false, fmt.Errorf("%w: source %s is empty", ErrNoText, ref)
	case len(text) > MaxInputBytes:
		return nil, false, fmt.Errorf("%w: source %s exceeds %d bytes", ErrTooLarge, ref, MaxInputBytes)
	}

	if in.KBID == uuid.Nil {
		return nil, false, fmt.Errorf("ingest: a %s source needs a knowledge base", in.SourceType)
	}

	data := []byte(text)
	sum := sha256Hex(data)
	name := sourceFileName(in.SourceName, in.SourceType, ref)

	// The row's id is needed before the write (it is part of the storage key),
	// so the existing row is read first and its id reused on a re-ingest.
	docID := uuid.New()
	existing, err := p.repo.FindDocumentBySource(ctx, in.KBID, in.SourceType, ref)
	switch {
	case err == nil:
		if existing.SHA256 == sum && existing.Status != knowledgedom.DocumentFailed {
			return existing, false, nil
		}
		docID = existing.ID
	case !errors.Is(err, knowledgedom.ErrNotFound):
		return nil, false, err
	}

	key := storageObjectKey(in.KBID, docID, name)
	if err := p.store.PutObject(ctx, p.bucket, key, sourceMIME, data); err != nil {
		return nil, false, fmt.Errorf("ingest: store source: %w", err)
	}

	doc, changed, err := p.repo.UpsertSourceDocument(ctx, knowledgedom.CreateDocumentInput{
		ID:         docID,
		KBID:       in.KBID,
		SourceName: name,
		SourceType: in.SourceType,
		SourceRef:  &ref,
		SourceURL:  strings.TrimSpace(in.SourceURL),
		MIME:       sourceMIME,
		Bytes:      int64(len(data)),
		SHA256:     sum,
		StorageKey: key,
		AddedBy:    in.AddedBy,
	})
	if err != nil {
		if errors.Is(err, knowledgedom.ErrNotFound) {
			p.deleteObjectBestEffort(ctx, key)
		}
		return nil, false, err
	}
	if changed {
		return doc, true, nil
	}
	// Another pass stored the same text between the read above and this write.
	// The object this call just wrote is byte-identical and lives under the
	// same key as the winner's, so it is left alone and the winner's row is
	// returned.
	doc, err = p.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, false, err
	}
	return doc, false, nil
}

// sourceFileName gives the source a name the parser can place: a title when
// there is one, the URL's host otherwise, always with the extension that says
// "this is Markdown text".
func sourceFileName(title string, sourceType knowledgedom.SourceType, ref string) string {
	name := strings.TrimSpace(title)
	if name == "" {
		if sourceType == knowledgedom.SourceWeb {
			name = pageHost(ref)
		}
	}
	if name == "" {
		name = "document"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
	}
	return name
}

// pageHost is the fallback name of a page with no title.
func pageHost(rawURL string) string {
	rest := rawURL
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}
