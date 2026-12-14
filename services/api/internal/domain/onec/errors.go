package onec

import "errors"

// Domain errors. The repository returns ErrNotFound, ErrNameTaken and
// ErrUnknownConnection; the service adds the validation and request ones. The
// presenter maps ErrNotFound to 404, ErrNameTaken to 409, ErrPasswordUnreadable
// to 409 and the rest of the caller mistakes to 400.
var (
	// ErrNotFound is a connection that does not exist (or was already
	// deleted).
	ErrNotFound = errors.New("onec connection: not found")
	// ErrNameTaken is a second connection with the same name
	// (case-insensitive) in the workspace.
	ErrNameTaken = errors.New("onec connection: a connection with this name already exists")
	// ErrNameRequired is an empty or overly long name.
	ErrNameRequired = errors.New("onec connection: name is required and must be at most 100 characters")
	// ErrURLInvalid is a publication URL that is not an http(s) address
	// with a host.
	ErrURLInvalid = errors.New("onec connection: url must be an http(s) address of the OData publication")
	// ErrDatabaseRequired is an overly long infobase label.
	ErrDatabaseRequired = errors.New("onec connection: base name must be at most 128 characters")
	// ErrUsernameRequired is an empty or overly long user name.
	ErrUsernameRequired = errors.New("onec connection: username is required and must be at most 128 characters")
	// ErrUnknownConnection is a binding target that does not exist.
	ErrUnknownConnection = errors.New("onec connection: one of the selected connections does not exist")
	// ErrPasswordUnreadable is a stored password the configured key cannot
	// decrypt — typically a deployment that enabled ENCRYPTION_KEY after the
	// connection was saved. The admin has to re-enter the password.
	ErrPasswordUnreadable = errors.New("onec connection: the stored password cannot be decrypted with the current key; enter it again")
	// ErrNotBound is a connection the calling agent may not use: it does not
	// exist, is not bound to the agent, or the binding is disabled. All three
	// answer the same way on purpose.
	ErrNotBound = errors.New("onec connection: this connection is not available to the agent")
	// ErrEntityUnknown is an entity set the publication's $metadata does not
	// list. It is also the guard that keeps a caller-supplied name out of the
	// request path: only names that came from the metadata are requested.
	ErrEntityUnknown = errors.New("onec connection: the entity is not in the publication's metadata")
	// ErrRequestFailed is the publication's own failure to answer a request
	// it accepted: a timeout, a 5xx, an unparsable body.
	ErrRequestFailed = errors.New("onec connection: the request to 1C failed")
	// ErrMetadataUnreadable is a $metadata document this build cannot parse.
	ErrMetadataUnreadable = errors.New("onec connection: the $metadata answer could not be read")
)

// IsValidationError reports whether err is a caller mistake, so the presenter
// can answer 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrNameTaken, ErrNameRequired, ErrURLInvalid, ErrDatabaseRequired,
		ErrUsernameRequired, ErrUnknownConnection,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
