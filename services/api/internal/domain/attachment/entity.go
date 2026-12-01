// Package attachmentdom defines the file/attachment aggregate and its domain contracts.
package attachmentdom

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// UploadStatus represents the lifecycle of a file upload.
type UploadStatus string

// Upload status values for the File lifecycle.
const (
	UploadStatusPending  UploadStatus = "pending"
	UploadStatusUploaded UploadStatus = "uploaded"
	UploadStatusFailed   UploadStatus = "failed"
)

// MaxAttachmentContentSize bounds how large a file GetAttachmentContent will
// read into memory. This is a hard backend ceiling, set comfortably above
// the MCP server's own inline-read limits (2 MiB text / 5 MiB images) so
// those remain the binding constraint in practice.
const MaxAttachmentContentSize = 10 * 1024 * 1024 // 10 MiB

// MaxStoredExtractChars caps how much extracted text one attachment keeps.
// The prompt-side budget is far smaller (the runner trims to its own per-file
// and per-turn character budgets), so this only stops a hundred-page dump
// from turning one row into a megabyte of TEXT.
const MaxStoredExtractChars = 200_000

// Upload limits that apply when no superadmin has configured any. The
// workspace_settings row carries the same defaults (migration 000119) so the
// admin form and an unconfigured instance agree; these constants are what the
// service falls back to when the policy provider is missing or fails.
const (
	DefaultMaxFilesPerTurn = 10
	DefaultMaxTurnBytes    = int64(40 * 1024 * 1024) // 40 MiB
)

// defaultBlockedExtensions are the executable and packed-medium extensions a
// human upload refuses. A file lands in the sandbox working directory, where
// the agent runs code, so the list is a blacklist rather than a whitelist:
// trackers are filled with contract scans, exports and logs, and a whitelist
// would turn every unusual extension into an admin ticket while protecting
// against exactly the same thing.
var defaultBlockedExtensions = []string{
	"exe", "dll", "com", "msi", "scr", "pif", "jar", "deb", "rpm", "apk",
	"iso", "vbs", "vbe", "js", "jse", "ws", "fsh",
	"zip", "rar", "7z", "cab",
}

// DefaultBlockedExtensions returns a copy of the fallback blacklist, so a
// caller cannot mutate the package-level slice.
func DefaultBlockedExtensions() []string {
	out := make([]string, len(defaultBlockedExtensions))
	copy(out, defaultBlockedExtensions)
	return out
}

// ExtractStatus is the outcome of the text extraction an upload performs
// synchronously. A turn without a sandbox has no filesystem to read, so the
// extracted text is the only way the model sees the file at all.
type ExtractStatus string

// Extraction outcomes. `none` means nothing was attempted (an artifact the
// agent produced, or a file uploaded before this feature), which is
// deliberately distinct from `failed` — "we tried and could not" — and from
// `skipped` — "no extractor is configured for this format".
const (
	ExtractNone     ExtractStatus = "none"
	ExtractReady    ExtractStatus = "ready"
	ExtractFailed   ExtractStatus = "failed"
	ExtractSkipped  ExtractStatus = "skipped"
	ExtractTooLarge ExtractStatus = "too_large"
)

// UploadPolicy is the superadmin-configured shape of one human upload: which
// extensions are refused and how much a single turn may carry.
type UploadPolicy struct {
	BlockedExtensions []string
	// MaxFileBytes bounds one file. It never exceeds MaxAttachmentContentSize,
	// because the multipart path buffers the whole body in memory.
	MaxFileBytes    int64
	MaxFilesPerTurn int
	MaxTurnBytes    int64
	// PresignedEnabled switches on the path where the browser puts the bytes
	// straight into the object store. The API never sees them, so that path is
	// not bound by MaxAttachmentContentSize — which is the whole reason it exists.
	// Off means an oversized file simply cannot be brought into a dialog.
	PresignedEnabled bool
	// PresignedMaxFileBytes bounds the direct path, up to MaxPresignedFileBytes.
	PresignedMaxFileBytes int64
}

// AllowsExtension reports whether ext (lowercase, with or without the leading
// dot) may be uploaded under this policy.
func (p UploadPolicy) AllowsExtension(ext string) bool {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		return true
	}
	for _, blocked := range p.BlockedExtensions {
		if strings.TrimPrefix(strings.ToLower(strings.TrimSpace(blocked)), ".") == ext {
			return false
		}
	}
	return true
}

// FileLimit returns the effective per-file ceiling: the configured one, capped
// by the hard inline-read limit this package bounds every content read with.
func (p UploadPolicy) FileLimit() int64 {
	if p.MaxFileBytes > 0 && p.MaxFileBytes < MaxAttachmentContentSize {
		return p.MaxFileBytes
	}
	return MaxAttachmentContentSize
}

// MaxPresignedFileBytes is the hard ceiling of the direct browser-to-store path.
// Past it a file is not an input to a conversation but an artifact, and tasks
// already have their own upload flow for that.
const MaxPresignedFileBytes int64 = 50 * 1024 * 1024

// PresignedLimit returns the per-file ceiling of the direct upload path, or 0
// when that path is switched off. A configured value above the hard ceiling is
// clamped rather than honoured: the ceiling is about what a sandbox should be
// handed, not about how much the settings form lets you type.
func (p UploadPolicy) PresignedLimit() int64 {
	if !p.PresignedEnabled {
		return 0
	}
	if p.PresignedMaxFileBytes <= 0 || p.PresignedMaxFileBytes > MaxPresignedFileBytes {
		return MaxPresignedFileBytes
	}
	return p.PresignedMaxFileBytes
}

// File is the central metadata record for every object stored in the
// object store.  It is shared across all entities that can hold attachments.
type File struct {
	ID                uuid.UUID
	StorageKey        string
	Bucket            string
	FileName          string
	ContentType       string
	FileSize          int64
	UploadStatus      UploadStatus
	MultipartUploadID *string
	UploadedBy        *uuid.UUID
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TaskAttachment is the join record that links a confirmed File to a Task.
type TaskAttachment struct {
	ID        uuid.UUID
	TaskID    uuid.UUID
	FileID    uuid.UUID
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	// Eagerly-loaded file details (populated by ListTaskAttachments).
	File *File
}

// ConversationAttachment is the join record that links a confirmed File to an
// agent conversation — phase 4.8's artifact files (docx/xlsx reports, charts,
// HTML pages) an agent produced for the reader. The bytes live in the same
// files table task attachments use; this only records the association and who
// attached it.
type ConversationAttachment struct {
	ID             uuid.UUID
	ConversationID uuid.UUID
	FileID         uuid.UUID
	CreatedBy      *uuid.UUID
	CreatedAt      time.Time
	// ExtractText/ExtractStatus describe the text pulled out of the file at
	// upload time (migration 000119). Only a human upload fills them: an
	// agent's artifact is already the model's own output, and extracting it
	// again would slow down every turn's collection step for nothing.
	ExtractText   string
	ExtractStatus ExtractStatus
	// Eagerly-loaded file details (populated by the conversation-attachment
	// queries), so a caller never needs a second FindFileByID round trip.
	File *File
}
