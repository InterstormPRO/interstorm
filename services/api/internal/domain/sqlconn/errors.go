package sqlconn

import (
	"errors"
)

// Domain errors. The repository returns ErrNotFound, ErrNameTaken and
// ErrUnknownConnection; the service adds the validation ones. The presenter
// maps ErrNotFound to 404, ErrNameTaken to 409 and everything else here to
// 400.
var (
	// ErrNotFound is a connection that does not exist (or was already
	// deleted).
	ErrNotFound = errors.New("sql connection: not found")
	// ErrNameTaken is a second connection with the same name
	// (case-insensitive) in the workspace.
	ErrNameTaken = errors.New("sql connection: a connection with this name already exists")
	// ErrNameRequired is an empty or overly long name.
	ErrNameRequired = errors.New("sql connection: name is required and must be at most 100 characters")
	// ErrEngineInvalid is an engine this build does not speak.
	ErrEngineInvalid = errors.New("sql connection: engine must be one of postgresql, mysql, sqlserver")
	// ErrHostRequired is an empty or overly long host.
	ErrHostRequired = errors.New("sql connection: host is required and must be at most 255 characters")
	// ErrPortInvalid is a port outside 1-65535.
	ErrPortInvalid = errors.New("sql connection: port must be between 1 and 65535")
	// ErrDatabaseRequired is an empty or overly long database name.
	ErrDatabaseRequired = errors.New("sql connection: database is required and must be at most 128 characters")
	// ErrUsernameRequired is an empty or overly long user name.
	ErrUsernameRequired = errors.New("sql connection: username is required and must be at most 128 characters")
	// ErrTLSModeInvalid is a TLS mode other than disable or require.
	ErrTLSModeInvalid = errors.New("sql connection: tls mode must be disable or require")
	// ErrUnknownConnection is a binding target that does not exist.
	ErrUnknownConnection = errors.New("sql connection: one of the selected connections does not exist")
	// ErrPasswordUnreadable is a stored password the configured key cannot
	// decrypt — typically a deployment that enabled ENCRYPTION_KEY after the
	// connection was saved. The admin has to re-enter the password.
	ErrPasswordUnreadable = errors.New("sql connection: the stored password cannot be decrypted with the current key; enter it again")
	// ErrNotBound is a connection the calling agent may not use: it does not
	// exist, is not bound to the agent, or the binding is disabled. All three
	// answer the same way on purpose — an agent has no business learning
	// which connections exist elsewhere in the workspace.
	ErrNotBound = errors.New("sql connection: this connection is not available to the agent")
	// ErrQueryRejected is a statement platform/sqlguard refused. The wrapped
	// cause carries the guard's own explanation, which the agent needs in
	// order to fix the query.
	ErrQueryRejected = errors.New("sql connection: the query is not allowed")
	// ErrQueryFailed is the database's own answer to a statement it accepted
	// but could not run: a syntax error past the guard, a missing table, a
	// timeout.
	ErrQueryFailed = errors.New("sql connection: the query failed")
	// ErrTableRequired is a schema introspection call without a schema or a
	// table name.
	ErrTableRequired = errors.New("sql connection: schema and table are required")
)

// IsValidationError reports whether err is a caller mistake, so the presenter
// can answer 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrNameTaken, ErrNameRequired, ErrEngineInvalid, ErrHostRequired, ErrPortInvalid,
		ErrDatabaseRequired, ErrUsernameRequired, ErrTLSModeInvalid, ErrUnknownConnection,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
