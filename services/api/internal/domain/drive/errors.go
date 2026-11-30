package drive

import "errors"

// Domain errors. The repository returns ErrNotFound and ErrNameTaken; the
// service adds the validation ones and the provider edges add ErrAccessRevoked,
// ErrFolderNotFound and ErrFileTooLarge. The presenter maps ErrNotFound to 404,
// ErrNameTaken to 409 and the rest here to 400, except the access error, which
// is a 409 like the automation block one: the node exists, its credential does
// not work any more.
var (
	// ErrNotFound is a connector, account or ledger row that does not exist.
	ErrNotFound = errors.New("drive: not found")
	// ErrNameTaken is a second connector (or account) with the same name in
	// the same scope.
	ErrNameTaken = errors.New("drive: a connector with this name already exists")
	// ErrNameRequired is an empty or overly long name.
	ErrNameRequired = errors.New("drive: name is required and must be at most 100 characters")
	// ErrProviderInvalid is a provider this build does not speak.
	ErrProviderInvalid = errors.New("drive: provider must be yandex_disk")
	// ErrCredentialKindInvalid is a kind other than oauth or token.
	ErrCredentialKindInvalid = errors.New("drive: credential kind must be oauth or token")
	// ErrCredentialRequired is a token-kind connector created without a
	// token.
	ErrCredentialRequired = errors.New("drive: a token is required")
	// ErrCredentialUnreadable is a stored credential the configured key
	// cannot decrypt: the deployment enabled ENCRYPTION_KEY after the row was
	// saved, so it has to be entered again.
	ErrCredentialUnreadable = errors.New("drive: the stored credential cannot be decrypted with the current key; enter it again")
	// ErrAccessRevoked is the provider refusing the credential: an expired or
	// revoked token. The node that hit it pauses instead of silently
	// skipping files.
	ErrAccessRevoked = errors.New("drive: the account access was revoked; reconnect it")
	// ErrFolderNotFound is a folder the provider does not have (deleted,
	// renamed, or never visible to this account).
	ErrFolderNotFound = errors.New("drive: the folder was not found")
	// ErrFolderRequired is a node without a folder path (the connection and
	// personal modes address a folder by path).
	ErrFolderRequired = errors.New("drive: a folder path is required")
	// ErrPublicKeyInvalid is a public link that is not a Yandex share link.
	ErrPublicKeyInvalid = errors.New("drive: the public link is not valid")
	// ErrAccessInvalid is an access combination the node cannot use, e.g.
	// "connection" mode without a connector id.
	ErrAccessInvalid = errors.New("drive: the node's access settings are incomplete")
	// ErrAccountNotOwned is a personal account that belongs to another
	// member: a node may only read as its own author's accounts.
	ErrAccountNotOwned = errors.New("drive: this account belongs to another member")
	// ErrOAuthNotConfigured is the OAuth mode used on a deployment with no
	// YANDEX_OAUTH_CLIENT_ID/SECRET: the token mode still works there.
	ErrOAuthNotConfigured = errors.New("drive: the OAuth application is not configured on this installation")
	// ErrOAuthStateInvalid is a callback whose signed state is missing,
	// malformed, expired or signed with another key.
	ErrOAuthStateInvalid = errors.New("drive: the OAuth state is invalid or expired")
	// ErrFileTooLarge is a file above the node's size cap. It is recorded as
	// skipped with this message rather than retried.
	ErrFileTooLarge = errors.New("drive: the file is larger than the node's limit")
	// ErrNodePaused is a run refused because the node is paused: its access
	// is revoked or its queue outgrew the cap.
	ErrNodePaused = errors.New("drive: the node is paused")
)

// IsValidationError reports whether err is a caller mistake, so the presenter
// answers 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrNameTaken, ErrNameRequired, ErrProviderInvalid, ErrCredentialKindInvalid,
		ErrCredentialRequired, ErrFolderRequired, ErrPublicKeyInvalid, ErrAccessInvalid,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
