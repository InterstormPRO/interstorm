package attachmentdom

import (
	"context"

	"github.com/google/uuid"
)

// MemoryFileService stores the bytes an agent memory keeps and reads them back.
//
// It is a separate, small contract rather than more methods on Service because
// the two sides belong to different aggregates: the bytes live in this package's
// files registry and object store, while the join row that ties one of them to a
// memory belongs to the agent aggregate (AgentMemoryFile) and is written by the
// agent service through its own repository. Service stays conversation- and
// task-shaped; this is the one piece of file storage an agent memory needs.
//
// The pattern is AvatarService's: another aggregate delegates the file part to
// the attachment service, which owns the store client, the workspace upload
// policy and the text extractor.
type MemoryFileService interface {
	// StoreMemoryFile writes data into the object store under the memory's own
	// prefix, records the files row, and reads the file's text out
	// synchronously — a memory is delivered to a working directory that may not
	// exist (a chat turn has no filesystem), so the extracted text is the only
	// way a file the agent cannot open still reaches the model.
	//
	// The workspace upload policy applies exactly as it does to a person's
	// conversation upload: a blocked extension is refused and a file past the
	// per-file ceiling is refused. An extraction failure is a status, never a
	// rejected upload — the bytes are what the caller asked to keep.
	//
	// The join row is NOT created here; the caller records it with the returned
	// StoredMemoryFile and is responsible for unwinding this call's writes if
	// that insert fails (StoreMemoryFile leaves nothing behind on its own
	// error paths, but a caller that stores several files and then fails has to
	// clean up the ones already stored).
	StoreMemoryFile(ctx context.Context, in StoreMemoryFileInput) (*StoredMemoryFile, error)

	// ReadStoredFile loads the bytes of an already-stored file into memory.
	// Bounded by MaxAttachmentContentSize, the same ceiling every inline read in
	// this package honours — a memory file is stored under it, so a row that
	// somehow points past it is refused rather than fully loaded.
	ReadStoredFile(ctx context.Context, file *File) ([]byte, error)

	// DropStoredFiles best-effort removes objects and files rows written by
	// StoreMemoryFile. It exists for the caller's rollback: a memory that carries
	// several files and fails partway must not leave objects nothing references.
	// Errors are dropped, not returned — the caller is on a path that already has
	// an error to report, and an orphaned blob must not mask the reason the
	// request failed. The same shape as AvatarService.DeleteAvatarObjects.
	DropStoredFiles(ctx context.Context, files ...*File)
}

// StoreMemoryFileInput carries one file to put into an agent memory.
type StoreMemoryFileInput struct {
	// MemoryID is the memory the file belongs to. It only names the object's
	// storage prefix (`memories/<memoryID>/…`), so nothing here depends on the
	// agent aggregate; the row that records the association is the caller's.
	MemoryID uuid.UUID
	FileName string
	// ContentType is the client's guess; an empty value is resolved from the
	// extension and then falls back to application/octet-stream.
	ContentType string
	Data        []byte
	// UploadedBy is the account behind the upload when there was one — a human
	// in the settings UI, or nil for a file the agent stored on its own
	// initiative. Attribution only.
	UploadedBy *uuid.UUID
}

// StoredMemoryFile is what StoreMemoryFile produced: the registry row plus the
// text read out of it, which the caller stores on the join row together.
type StoredMemoryFile struct {
	File          *File
	ExtractText   string
	ExtractStatus ExtractStatus
}
