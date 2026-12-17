package attachmentsvc

import (
	"context"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
)

// This file implements the conversation half of the attachment service —
// phase 4.8's artifacts. A conversation attachment is a normal files-table
// row (the same registry task attachments use) joined to an agent
// conversation by conversation_attachments. Unlike the task flow, which hands
// the client a presigned PUT, these uploads come from a server-side caller
// that already holds the bytes (the agent-runner collecting a sandbox
// workspace, or the MCP server attaching a file it produced), so the API
// writes the object itself.
//
// The same files row is what makes "attach this artifact to a task" free:
// task_attachments adds a second join on an object that already exists (see
// AttachConversationAttachmentToTask below).

// PolicyProvider supplies the superadmin's human-upload limits. It is an
// interface rather than a settingsdom import because a domain service must not
// reach into a sibling service; bootstrap/app.go adapts settingsService onto
// it.
type PolicyProvider interface {
	UploadPolicy(ctx context.Context) (attachmentdom.UploadPolicy, error)
}

// WithUploadPolicy attaches the workspace upload policy.
func (s *Service) WithUploadPolicy(p PolicyProvider) *Service {
	s.uploadPolicy = p
	return s
}

// WithExtractor attaches the synchronous text extractor.
func (s *Service) WithExtractor(e *Extractor) *Service {
	s.extract = e
	return s
}

// policy resolves the effective limits, falling back to the domain defaults
// when no provider is wired or the settings row cannot be read. Rejecting an
// upload because the policy lookup failed would punish the user for an
// infrastructure problem, and the blacklist is a defence in depth rather than
// the only thing standing between a file and execution.
func (s *Service) policy(ctx context.Context) attachmentdom.UploadPolicy {
	fallback := attachmentdom.UploadPolicy{
		BlockedExtensions: attachmentdom.DefaultBlockedExtensions(),
		MaxFileBytes:      attachmentdom.MaxAttachmentContentSize,
		MaxFilesPerTurn:   attachmentdom.DefaultMaxFilesPerTurn,
		MaxTurnBytes:      attachmentdom.DefaultMaxTurnBytes,
		// The direct path is on by default: it is the only way to bring a file
		// bigger than the multipart ceiling into a dialog, and a deployment
		// without a settings row must behave like the migration's defaults.
		PresignedEnabled:      true,
		PresignedMaxFileBytes: attachmentdom.MaxPresignedFileBytes,
	}
	if s.uploadPolicy == nil {
		return fallback
	}
	p, err := s.uploadPolicy.UploadPolicy(ctx)
	if err != nil {
		return fallback
	}
	if len(p.BlockedExtensions) == 0 {
		p.BlockedExtensions = fallback.BlockedExtensions
	}
	if p.MaxFileBytes <= 0 {
		p.MaxFileBytes = fallback.MaxFileBytes
	}
	if p.MaxFilesPerTurn <= 0 {
		p.MaxFilesPerTurn = fallback.MaxFilesPerTurn
	}
	if p.MaxTurnBytes <= 0 {
		p.MaxTurnBytes = fallback.MaxTurnBytes
	}
	if p.PresignedMaxFileBytes <= 0 {
		p.PresignedMaxFileBytes = fallback.PresignedMaxFileBytes
	}
	return p
}

// AttachConversationFile stores in.Data in the object store and links it to
// the conversation. See the interface doc for the contract.
func (s *Service) AttachConversationFile(ctx context.Context, in attachmentdom.AttachConversationFileInput) (*attachmentdom.ConversationAttachment, error) {
	name := strings.TrimSpace(in.FileName)
	if name == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if len(in.Data) == 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}
	if int64(len(in.Data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, attachmentdom.ErrAttachmentContentTooLarge
	}

	// A person's upload goes through the workspace policy; an agent's artifact
	// does not, because the agent's own tools are what produced that file and
	// the thread already shows it.
	var (
		policy        attachmentdom.UploadPolicy
		extractText   string
		extractStatus = attachmentdom.ExtractNone
	)
	if in.ActorIsHuman {
		policy = s.policy(ctx)
		if !policy.AllowsExtension(filepath.Ext(name)) {
			return nil, attachmentdom.ErrAttachmentTypeBlocked
		}
		if int64(len(in.Data)) > policy.FileLimit() {
			return nil, attachmentdom.ErrAttachmentTooLarge
		}
		// Extraction runs before anything is written so the row is stored with
		// its text in one insert. A failure is a status, never a rejected
		// upload: the bytes are what the user asked to keep.
		if s.extract != nil {
			extractText, extractStatus = s.extract.Extract(ctx, name, in.ContentType, in.Data)
		}
	}

	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// The storage key is built from a fresh UUID plus the (validated) extension,
	// never from the file name itself: a name is user/model-controlled text and
	// must not be able to steer the key to another prefix.
	key := fmt.Sprintf("conversations/%s/%s%s", in.ConversationID, uuid.NewString(), storedFileExt(name))
	if err := s.store.PutObject(ctx, s.bucket, key, contentType, in.Data); err != nil {
		return nil, fmt.Errorf("attachment svc: put conversation object: %w", err)
	}

	now := time.Now().UTC()
	file := &attachmentdom.File{
		ID:           uuid.New(),
		StorageKey:   key,
		Bucket:       s.bucket,
		FileName:     name,
		ContentType:  contentType,
		FileSize:     int64(len(in.Data)),
		UploadStatus: attachmentdom.UploadStatusUploaded,
		UploadedBy:   in.CreatedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateFile(ctx, file); err != nil {
		// The object is already there; drop it rather than leaving an orphaned
		// blob nobody will ever reference.
		_ = s.store.DeleteObject(ctx, s.bucket, key)
		return nil, fmt.Errorf("attachment svc: create conversation file: %w", err)
	}

	a := &attachmentdom.ConversationAttachment{
		ID:             uuid.New(),
		ConversationID: in.ConversationID,
		FileID:         file.ID,
		CreatedBy:      in.CreatedBy,
		CreatedAt:      now,
		ExtractText:    extractText,
		ExtractStatus:  extractStatus,
	}
	if err := s.repo.CreateConversationAttachment(ctx, a); err != nil {
		_ = s.repo.DeleteFile(ctx, file.ID)
		_ = s.store.DeleteObject(ctx, s.bucket, key)
		return nil, fmt.Errorf("attachment svc: create conversation attachment: %w", err)
	}

	a.File = file
	return a, nil
}

// InitiateConversationUpload opens the direct path: a pending files row and a
// presigned session. The bytes never come here, so the size ceiling is the
// policy's presigned one and the only thing the API vouches for is the name,
// the extension and the conversation the key is filed under.
func (s *Service) InitiateConversationUpload(ctx context.Context, in attachmentdom.InitiateConversationUploadInput) (*attachmentdom.UploadSession, error) {
	name := strings.TrimSpace(in.FileName)
	if name == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		return nil, attachmentdom.ErrContentTypeEmpty
	}
	if in.FileSize <= 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}

	policy := s.policy(ctx)
	limit := policy.PresignedLimit()
	if limit <= 0 {
		return nil, fmt.Errorf("%w: direct upload is switched off, the per-file ceiling is %d bytes",
			attachmentdom.ErrAttachmentTooLarge, policy.FileLimit())
	}
	if in.FileSize > limit {
		return nil, fmt.Errorf("%w: at most %d bytes per file", attachmentdom.ErrAttachmentTooLarge, limit)
	}
	if !policy.AllowsExtension(filepath.Ext(name)) {
		return nil, attachmentdom.ErrAttachmentTypeBlocked
	}

	// Same key shape as the form path — conversations/<dialog>/<uuid><ext> — so
	// the read, the cleanup and the attach-to-task check treat both the same.
	fileID := uuid.New()
	key := fmt.Sprintf("conversations/%s/%s%s", in.ConversationID, fileID, storedFileExt(name))
	now := time.Now().UTC()
	uploadedBy := in.UploadedBy
	file := &attachmentdom.File{
		ID:           fileID,
		StorageKey:   key,
		Bucket:       s.bucket,
		FileName:     name,
		ContentType:  contentType,
		FileSize:     in.FileSize,
		UploadStatus: attachmentdom.UploadStatusPending,
		UploadedBy:   &uploadedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateFile(ctx, file); err != nil {
		return nil, fmt.Errorf("attachment svc: create pending conversation file: %w", err)
	}

	session := &attachmentdom.UploadSession{FileID: fileID}
	if in.FileSize < storage.MultipartThreshold {
		// A single PUT is enough; no multipart session to leave hanging if the
		// browser never comes back.
		uploadURL, err := s.store.PresignPutObject(ctx, s.bucket, key, contentType, presignedUploadTTL)
		if err != nil {
			_ = s.repo.DeleteFile(ctx, fileID)
			return nil, fmt.Errorf("attachment svc: presign conversation put: %w", err)
		}
		session.UploadURL = uploadURL
		return session, nil
	}

	mu, err := s.store.InitiateMultipartUpload(ctx, s.bucket, key, contentType, in.FileSize, storage.DefaultPartSize, presignedUploadTTL)
	if err != nil {
		_ = s.repo.DeleteFile(ctx, fileID)
		return nil, fmt.Errorf("attachment svc: initiate conversation multipart: %w", err)
	}
	// The upload id has to survive on the row: CompleteConversationUpload reads
	// it back, so a client that lost its session cannot complete somebody else's
	// object, and a finished upload is distinguishable from an abandoned one.
	if err := s.repo.UpdateFileStatus(ctx, fileID, attachmentdom.UploadStatusPending, &mu.UploadID); err != nil {
		_ = s.store.AbortMultipartUpload(ctx, s.bucket, key, mu.UploadID)
		_ = s.repo.DeleteFile(ctx, fileID)
		return nil, fmt.Errorf("attachment svc: save conversation upload id: %w", err)
	}
	session.IsMultipart = true
	session.Multipart = mu
	return session, nil
}

// CompleteConversationUpload turns a finished direct upload into a conversation
// attachment: it closes the multipart session if there was one, marks the file
// uploaded and extracts the text out of the stored object.
func (s *Service) CompleteConversationUpload(ctx context.Context, in attachmentdom.CompleteConversationUploadInput) (*attachmentdom.ConversationAttachment, error) {
	file, err := s.repo.FindFileByID(ctx, in.FileID)
	if err != nil {
		return nil, err
	}
	if file.UploadStatus != attachmentdom.UploadStatusPending {
		return nil, attachmentdom.ErrUploadNotPending
	}
	// The session belongs to whoever asked for it. Without this a file id handed
	// to a colleague would let them push the attachment into the dialog and claim
	// its bytes as their own authorship.
	if file.UploadedBy == nil || *file.UploadedBy != in.CreatedBy {
		return nil, attachmentdom.ErrAttachmentNotAuthor
	}
	// A file registered under another dialog must not be relinked here; the key
	// carries the conversation id the session was opened for.
	if !strings.HasPrefix(file.StorageKey, "conversations/"+in.ConversationID.String()+"/") {
		return nil, attachmentdom.ErrAttachmentNotFound
	}

	switch {
	case file.MultipartUploadID != nil && in.UploadID == nil:
		return nil, attachmentdom.ErrMultipartUploadIDRequired
	case file.MultipartUploadID == nil && in.UploadID != nil:
		return nil, attachmentdom.ErrNotMultipartUpload
	case file.MultipartUploadID != nil && in.UploadID != nil && *in.UploadID != *file.MultipartUploadID:
		return nil, attachmentdom.ErrUploadIDMismatch
	case file.MultipartUploadID != nil && in.UploadID != nil && len(in.Parts) == 0:
		return nil, attachmentdom.ErrMultipartPartsEmpty
	}

	if in.UploadID != nil {
		parts := make([]storage.CompletedPart, 0, len(in.Parts))
		for _, p := range in.Parts {
			parts = append(parts, storage.CompletedPart{PartNumber: p.PartNumber, ETag: p.ETag})
		}
		if err := s.store.CompleteMultipartUpload(ctx, s.bucket, file.StorageKey, *in.UploadID, parts); err != nil {
			return nil, fmt.Errorf("attachment svc: complete conversation multipart: %w", err)
		}
	}

	if err := s.repo.UpdateFileStatus(ctx, in.FileID, attachmentdom.UploadStatusUploaded, nil); err != nil {
		return nil, fmt.Errorf("attachment svc: mark conversation file uploaded: %w", err)
	}
	file.UploadStatus = attachmentdom.UploadStatusUploaded

	// The text is read back from the store rather than taken from the request:
	// this path never held the bytes. Anything past the inline ceiling is left as
	// too_large — the file still reaches the sandbox and still downloads, the
	// sandbox-less turn simply gets the card line instead of its content.
	extractText, extractStatus := s.extractStoredObject(ctx, file)

	now := time.Now().UTC()
	a := &attachmentdom.ConversationAttachment{
		ID:             uuid.New(),
		ConversationID: in.ConversationID,
		FileID:         file.ID,
		CreatedBy:      &in.CreatedBy,
		CreatedAt:      now,
		ExtractText:    extractText,
		ExtractStatus:  extractStatus,
	}
	if err := s.repo.CreateConversationAttachment(ctx, a); err != nil {
		// The object stays uploaded and unlinked: the file-cleanup path owns
		// orphans, and rolling the status back would make a retry of this call
		// refuse an object that is already complete.
		return nil, fmt.Errorf("attachment svc: create completed conversation attachment: %w", err)
	}
	a.File = file
	return a, nil
}

// extractStoredObject reads back an object the browser uploaded directly and
// runs the same extraction the form path applies to its buffered bytes.
func (s *Service) extractStoredObject(ctx context.Context, file *attachmentdom.File) (string, attachmentdom.ExtractStatus) {
	if s.extract == nil {
		return "", attachmentdom.ExtractNone
	}
	if file.FileSize > maxExtractBytes {
		return "", attachmentdom.ExtractTooLarge
	}
	data, err := s.store.GetObject(ctx, s.bucket, file.StorageKey, maxExtractBytes+1)
	if err != nil {
		// The upload succeeded — the object is simply unreadable right now. That
		// is a status, not a rejected completion.
		return "", attachmentdom.ExtractFailed
	}
	return s.extract.Extract(ctx, file.FileName, file.ContentType, data)
}

// ListConversationAttachments returns every file attached to the conversation,
// oldest first.
func (s *Service) ListConversationAttachments(ctx context.Context, conversationID uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	return s.repo.ListConversationAttachments(ctx, conversationID)
}

// DeleteConversationAttachment removes one file from the conversation, and only
// for the account that uploaded it.
//
// Authorship is the whole rule: a project dialog is shared, so every member
// may read the file and attach it to a task, but letting a colleague delete
// what you uploaded would quietly take input out of a conversation you are
// still working in. An agent-created artifact carries the agent's id in
// created_by, so no human delete can remove it — that is the runner's
// business, and it never asks to.
func (s *Service) DeleteConversationAttachment(ctx context.Context, conversationID, attachmentID, actorID uuid.UUID) error {
	a, err := s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
	if err != nil {
		return err
	}
	if a.CreatedBy == nil || *a.CreatedBy != actorID {
		return attachmentdom.ErrAttachmentNotAuthor
	}
	return s.repo.DeleteConversationAttachment(ctx, conversationID, attachmentID)
}

// ResolveTurnAttachments validates the attachment ids one outgoing message
// carries and returns the rows in the caller's order.
//
// The per-turn count and volume caps are checked here rather than at upload
// time because "one turn" only becomes a thing when the message is sent: the
// composer lets a user stage six files and pick four of them, and counting at
// upload would have to un-count the two they dropped.
//
// Membership in the conversation is the only ownership tested. Authorship is
// not: everyone allowed to post in the dialog can already read every file in
// it, and the runner delivers the conversation's attachments to the sandbox
// regardless of who sent them, so naming one in a turn grants nothing new.
// Removing a file is the author-gated operation.
func (s *Service) ResolveTurnAttachments(ctx context.Context, conversationID uuid.UUID, attachmentIDs []uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	if len(attachmentIDs) == 0 {
		return nil, nil
	}
	policy := s.policy(ctx)
	if len(attachmentIDs) > policy.MaxFilesPerTurn {
		return nil, fmt.Errorf("%w: at most %d files per message", attachmentdom.ErrAttachmentQuotaExceeded, policy.MaxFilesPerTurn)
	}

	// One read of the conversation's list instead of one lookup per id: a
	// conversation holds a handful of files per turn, and the list is already
	// eagerly loaded with the file metadata the caps below need.
	all, err := s.repo.ListConversationAttachments(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]*attachmentdom.ConversationAttachment, len(all))
	for _, a := range all {
		byID[a.ID] = a
	}

	resolved := make([]*attachmentdom.ConversationAttachment, 0, len(attachmentIDs))
	seen := make(map[uuid.UUID]bool, len(attachmentIDs))
	var totalBytes int64
	for _, id := range attachmentIDs {
		if seen[id] {
			continue
		}
		a, ok := byID[id]
		if !ok {
			return nil, attachmentdom.ErrAttachmentNotFound
		}
		size := int64(0)
		if a.File != nil {
			size = a.File.FileSize
		}
		if totalBytes+size > policy.MaxTurnBytes {
			return nil, fmt.Errorf("%w: at most %d bytes of attachments per message", attachmentdom.ErrAttachmentQuotaExceeded, policy.MaxTurnBytes)
		}
		totalBytes += size
		seen[id] = true
		resolved = append(resolved, a)
	}
	return resolved, nil
}

// GetConversationAttachment returns one attachment of the conversation with
// its file metadata.
func (s *Service) GetConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (*attachmentdom.ConversationAttachment, error) {
	return s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
}

// ReadConversationAttachment loads the attachment's bytes out of the object
// store into memory. Mirrors GetAttachmentContent's size guard: the object is
// read with a one-byte-over-the-limit cap so an oversized object is truncated
// and rejected rather than fully loaded. Anything the presigned path took past
// that ceiling goes through OpenConversationAttachment instead.
func (s *Service) ReadConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) ([]byte, string, string, error) {
	a, err := s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
	if err != nil {
		return nil, "", "", err
	}
	if a.File == nil {
		return nil, "", "", attachmentdom.ErrFileNotFound
	}
	f := a.File
	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	data, err := s.store.GetObject(ctx, bucket, f.StorageKey, attachmentdom.MaxAttachmentContentSize+1)
	if err != nil {
		return nil, "", "", fmt.Errorf("attachment svc: get conversation object: %w", err)
	}
	if int64(len(data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, "", "", attachmentdom.ErrAttachmentContentTooLarge
	}
	return data, f.FileName, f.ContentType, nil
}

// OpenConversationAttachment is the same file without the memory cost: the
// object store's reader is handed straight to the caller, so a 50 MiB upload
// reaches the browser and the sandbox instead of being refused at the inline
// ceiling. The stored size is the one the upload recorded, which is what lets
// the response carry a real Content-Length; OpenObject's own figure wins when it
// has one.
func (s *Service) OpenConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (io.ReadCloser, string, string, int64, error) {
	a, err := s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
	if err != nil {
		return nil, "", "", 0, err
	}
	if a.File == nil {
		return nil, "", "", 0, attachmentdom.ErrFileNotFound
	}
	f := a.File
	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	body, size, err := s.store.OpenObject(ctx, bucket, f.StorageKey)
	if err != nil {
		return nil, "", "", 0, fmt.Errorf("attachment svc: open conversation object: %w", err)
	}
	if size <= 0 {
		size = f.FileSize
	}
	return body, f.FileName, f.ContentType, size, nil
}

// AttachConversationAttachmentToTask links an artifact of a conversation to a
// task. The stored object is shared, not copied: task_attachments and
// conversation_attachments both reference the same files row, so a report the
// agent produced once exists once and deleting either link leaves the other
// intact.
//
// Idempotent through CreateTaskAttachmentIfAbsent — attaching the same file to
// the same task twice returns the first attachment, which is what both callers
// need: the automatic link a task-triggered turn makes, and a human pressing
// "attach to task" on a card they already attached yesterday.
//
// The conversations/ prefix check mirrors AttachExistingFile's meetings/ guard:
// this method exists to link conversation artifacts, and must never become a
// way to attach any file whose id the caller happens to know.
func (s *Service) AttachConversationAttachmentToTask(ctx context.Context, projectID, taskID, actorID, conversationID, attachmentID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	a, err := s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
	if err != nil {
		return nil, err
	}
	if a.File == nil {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if !strings.HasPrefix(a.File.StorageKey, "conversations/") {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	attachment, err := repo.CreateTaskAttachmentIfAbsent(ctx, &attachmentdom.TaskAttachment{
		ID: uuid.New(), TaskID: taskID, FileID: a.FileID, CreatedBy: optionalUUID(actorID), CreatedAt: time.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("attachment svc: link conversation artifact to task: %w", err)
	}
	attachment.File = a.File
	return attachment, nil
}

// storedFileExt returns the lowercased file extension when
// it is short and purely alphanumeric, or "" otherwise. Keeping only that
// shape means the storage key's suffix can never contain a path separator, a
// query character or anything else that would matter downstream. Shared by every
// server-side write path that builds a key from a caller-supplied name (a
// conversation upload, an agent memory file).
func storedFileExt(fileName string) string {
	ext := strings.ToLower(filepath.Ext(fileName))
	if len(ext) < 2 || len(ext) > 16 {
		return ""
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return ext
}
