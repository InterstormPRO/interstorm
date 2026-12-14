package attachmentdom

import "errors"

// Sentinel errors returned by attachment domain operations.
var (
	ErrFileNotFound       = errors.New("file not found")
	ErrAttachmentNotFound = errors.New("attachment not found")
	// ErrInvalidCursor reports a malformed pagination cursor.
	ErrInvalidCursor    = errors.New("attachment: invalid cursor")
	ErrUploadNotPending = errors.New("file upload is not in pending state")
	ErrFileSizeZero     = errors.New("file size must be greater than zero")
	ErrFileNameEmpty    = errors.New("file name must not be empty")
	ErrContentTypeEmpty = errors.New("content type must not be empty")

	// ErrMultipartUploadIDRequired is returned when a file was initiated as a
	// multipart upload but the caller did not supply an upload_id on complete.
	ErrMultipartUploadIDRequired = errors.New("multipart upload requires an upload_id")
	// ErrNotMultipartUpload is returned when the caller supplies an upload_id
	// but the file was not initiated as a multipart upload.
	ErrNotMultipartUpload = errors.New("file was not initiated as a multipart upload")
	// ErrUploadIDMismatch is returned when the provided upload_id does not
	// match the upload session stored on the file record.
	ErrUploadIDMismatch = errors.New("upload_id does not match the recorded multipart upload session")
	// ErrDocFileMismatch is returned when a file does not belong to the
	// specified document (storage key prefix mismatch).
	ErrDocFileMismatch = errors.New("file does not belong to the specified document")
	// ErrMultipartPartsEmpty is returned when a multipart complete request
	// contains no parts.
	ErrMultipartPartsEmpty = errors.New("multipart upload requires at least one part")
	// ErrTaskNotInProject is returned when the referenced task does not belong
	// to the project specified in the request URL.
	ErrTaskNotInProject = errors.New("task does not belong to the specified project")
	// ErrDocNotInProject is returned when the referenced document does not
	// belong to the project specified in the request URL.
	ErrDocNotInProject = errors.New("document does not belong to the specified project")

	// ErrAttachmentContentTooLarge is returned when GetAttachmentContent is
	// asked to read a file larger than MaxAttachmentContentSize into memory.
	ErrAttachmentContentTooLarge = errors.New("attachment exceeds the maximum size that can be read inline")

	// ErrAttachmentTypeBlocked is returned when a human upload carries an
	// extension the workspace blacklist refuses. A file lands in the sandbox
	// working directory, so this is the guard that keeps an executable or an
	// archive out of a place where the agent runs code.
	ErrAttachmentTypeBlocked = errors.New("attachment type is not allowed in a conversation")
	// ErrAttachmentQuotaExceeded is returned when one message carries more
	// attached files, or more bytes of them, than the workspace allows per turn.
	ErrAttachmentQuotaExceeded = errors.New("conversation attachment limit exceeded for this message")
	// ErrAttachmentTooLarge is returned when one human upload exceeds the
	// configured per-file ceiling (distinct from ErrAttachmentContentTooLarge,
	// which is the inline-read ceiling a download hits).
	ErrAttachmentTooLarge = errors.New("attachment exceeds the maximum allowed upload size")
	// ErrAttachmentNotAuthor is returned when someone other than the account
	// that uploaded a file tries to remove it from the conversation. A project
	// dialog is shared, so every member may read and attach; only the author
	// may take the file away from the others.
	ErrAttachmentNotAuthor = errors.New("only the account that attached this file may remove it")

	// ErrAvatarTooLarge is returned when an avatar upload exceeds MaxAvatarUploadSize.
	ErrAvatarTooLarge = errors.New("avatar file exceeds the maximum allowed size")
	// ErrAvatarContentTypeInvalid is returned when an avatar upload's content
	// type is not in AvatarContentTypes.
	ErrAvatarContentTypeInvalid = errors.New("avatar content type must be image/png, image/jpeg, image/webp, or image/gif")
	// ErrAvatarDecodeFailed is returned when the uploaded bytes cannot be
	// decoded as an image of one of the accepted content types.
	ErrAvatarDecodeFailed = errors.New("uploaded file is not a valid image")
	// ErrAvatarDimensionsTooLarge is returned when an uploaded image's
	// declared pixel dimensions exceed MaxAvatarDecodeDimension, checked
	// before the full image is decoded into memory.
	ErrAvatarDimensionsTooLarge = errors.New("image dimensions exceed the maximum allowed for an avatar")
	// ErrAvatarOwnerMismatch is returned when a file being completed does not
	// belong to the claimed avatar owner (storage key prefix mismatch).
	ErrAvatarOwnerMismatch = errors.New("file does not belong to the specified avatar owner")
)
