package httpsecret

import "errors"

// Domain errors. The repository returns ErrNotFound and ErrNameTaken; the
// service adds the validation ones. The presenter maps ErrNotFound to 404,
// ErrNameTaken and the value errors to 409/400 through IsValidationError.
var (
	// ErrNotFound is a secret that does not exist, was deleted, or belongs to
	// another project. The last case answers identically on purpose: a node
	// author must not be able to probe which ids exist elsewhere.
	ErrNotFound = errors.New("http secret: not found")
	// ErrNameTaken is a second secret with the same name in the same scope.
	ErrNameTaken = errors.New("http secret: a secret with this name already exists")
	// ErrNameRequired is an empty or overly long label.
	ErrNameRequired = errors.New("http secret: name is required and must be at most 100 characters")
	// ErrValueRequired is an empty or overly long secret. An empty value would
	// make every node that references it send a malformed header, so it is
	// rejected on the way in rather than at request time.
	ErrValueRequired = errors.New("http secret: value is required and must be at most 4096 characters")
	// ErrValueUnreadable is stored ciphertext the current key cannot decrypt —
	// typically a deployment that enabled ENCRYPTION_KEY after the secret was
	// saved. The operator has to enter the value again.
	ErrValueUnreadable = errors.New("http secret: the stored value cannot be decrypted with the current key; enter it again")
	// ErrValueInConfig is a node config that still embeds something looking like
	// a credential in a field designed to hold a reference. Reported by the
	// strict (activation) validation so a live automation cannot keep leaking.
	ErrValueInConfig = errors.New("automation node: this field must reference a secret, not hold its value")
)

// IsValidationError reports whether err is a caller mistake, so the presenter
// answers 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{ErrNameTaken, ErrNameRequired, ErrValueRequired, ErrValueInConfig} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
