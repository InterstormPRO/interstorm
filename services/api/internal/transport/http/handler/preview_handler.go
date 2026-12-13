package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/officeconvert"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/preview"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// PDF previews of Office documents.
//
// An attachment content endpoint accepts ?preview=pdf to ask for a browser-
// renderable rendering of a docx/xlsx/pptx (and their legacy/ODF siblings):
// the API converts the document with LibreOffice once, caches the PDF in the
// object store, and serves it inline so the preview dialog can iframe it.
// Task attachments also accept ?preview=1, which serves the file itself inline
// for the types a browser renders safely — that is what puts task attachments
// in the same in-app preview dialog the chat artifacts already use.
//
// Every other query value leaves the endpoint's original behaviour untouched:
// the conversation endpoint stays inline-or-download by type, the task
// endpoint stays a forced download.

// previewQuery is the switch shared by both content endpoints.
const previewQuery = "preview"

// Attachment content responses are not content-addressed, so they may only be
// cached for a short while — the same ceiling the conversation endpoint has
// always used.
const attachmentPreviewCacheControl = "private, max-age=300"

// writeOfficePreview renders an Office document to PDF and serves it inline.
//
// load is only called on a cache miss (preview.Service owns the cache), so a
// second viewer of the same artifact never re-reads the original.
func writeOfficePreview(
	w http.ResponseWriter,
	r *http.Request,
	svc *preview.Service,
	fileID uuid.UUID,
	fileName, contentType string,
	load preview.Loader,
) {
	if !svc.Enabled() {
		presenter.Error(w, r, apierr.New(apierr.CodePreviewUnavailable, "document preview is not available"))
		return
	}
	if !svc.Supports(fileName, contentType) {
		presenter.Error(w, r, apierr.New(apierr.CodePreviewUnsupported, "this file type has no document preview"))
		return
	}

	pdf, err := svc.PDF(r.Context(), fileID, fileName, contentType, load)
	if err != nil {
		switch {
		case errors.Is(err, officeconvert.ErrTooLarge):
			presenter.Error(w, r, attachmentdom.ErrAttachmentContentTooLarge)
		case errors.Is(err, officeconvert.ErrUnsupportedFormat):
			presenter.Error(w, r, apierr.New(apierr.CodePreviewUnsupported, "this file type has no document preview"))
		case errors.Is(err, context.Canceled):
			// The reader closed the dialog mid-conversion; there is nobody
			// left to read a body, and logging it would only be noise.
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			slog.Warn("attachment preview: document could not be rendered",
				"attachment_id", fileID, "file_name", fileName, "error", err)
			presenter.Error(w, r, apierr.New(apierr.CodePreviewUnavailable,
				"the document could not be prepared for preview"))
		}
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; frame-ancestors 'self'")
	w.Header().Set("Content-Disposition", conversationAttachmentContentDisposition("inline", previewPDFName(fileName)))
	w.Header().Set("Cache-Control", attachmentPreviewCacheControl)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdf)
}

// writeAttachmentBytes writes an attachment with the headers the in-app
// preview needs: inline when the browser can render the type without
// executing as Interstorm PRO's origin (see conversationAttachmentResponsePolicy), a
// download otherwise. forceDownload also means the caller asked for the file
// itself, so the safe-inline rule is skipped on purpose.
func writeAttachmentBytes(w http.ResponseWriter, fileName, contentType string, forceDownload bool, data []byte) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	inline, csp := conversationAttachmentResponsePolicy(contentType, forceDownload)
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", conversationAttachmentContentDisposition(disposition, fileName))
	w.Header().Set("Cache-Control", attachmentPreviewCacheControl)
	if csp != "" {
		w.Header().Set("Content-Security-Policy", csp)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// previewPDFName is the download name of a rendered document: the original
// name with its extension swapped for .pdf.
func previewPDFName(fileName string) string {
	name := strings.TrimSpace(fileName)
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	if name == "" {
		name = "document"
	}
	return name + ".pdf"
}
