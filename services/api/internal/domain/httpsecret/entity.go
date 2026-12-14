// Package httpsecret holds the named secret values an outbound automation
// block references instead of embedding.
//
// A call_api or docauto_send_document node used to keep its Authorization
// header inside automation_nodes.config, which the builder round-trips to
// anyone with workflows:read. The fix is not to mask that field — the builder
// has to render the node it loaded — it is to stop storing the credential
// there: the config carries a reference, and the value lives in this table,
// sealed with the same key as every other connector credential.
//
// A row is a VALUE only. The header name stays in the node config, because
// "Authorization" is not a secret and one value may need to be sent under
// whichever name the receiving system expects.
package httpsecret

import (
	"time"

	"github.com/google/uuid"
)

// Limits shared by the service and the settings screen.
const (
	// MaxNameLength bounds a secret's label. Names are unique per scope,
	// case-insensitively.
	MaxNameLength = 100
	// MaxValueLength bounds the secret itself. A JWT or an opaque API key with
	// a prefix is well under this; the cap exists so a pasted blob cannot
	// become a column value.
	MaxValueLength = 4096
)

// RefPrefix marks a config string as a reference to a secret row rather than a
// literal value. A node's url, header value or body may hold it, and the worker
// replaces it with the plaintext immediately before the request is built.
const RefPrefix = "secret:"

// Value is one named secret. The plaintext is present only in the value
// returned by the repository read the worker decrypts; every other read leaves
// it empty, and no API response carries it.
type Value struct {
	ID uuid.UUID
	// ProjectID is the owning project; nil means the whole workspace may use
	// the secret.
	ProjectID *uuid.UUID
	Name      string
	// SecretValue is the sealed ciphertext, or plaintext on a deployment
	// without ENCRYPTION_KEY. Empty in every list response.
	SecretValue string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// CreateInput is the write model for a new secret.
type CreateInput struct {
	// ProjectID scopes the secret to one project; nil makes it workspace-wide.
	ProjectID *uuid.UUID
	Name      string
	Value     string
	CreatedBy *uuid.UUID
}

// UpdateInput is a partial update: nil fields are left alone. A non-nil Value
// replaces the stored secret — nil keeps it, which is what the edit form sends
// when the operator only renames the row.
type UpdateInput struct {
	Name  *string
	Value *string
}

// IsRef reports whether a config string is a reference rather than a literal.
func IsRef(raw string) bool {
	return len(raw) > len(RefPrefix) && raw[:len(RefPrefix)] == RefPrefix
}

// RefID parses the secret id out of a reference. An unparsable reference is not
// a valid reference: callers treat it as a literal they cannot resolve, which
// is what makes a half-typed "secret:" value fail loudly at activation time
// instead of being sent to the callee verbatim.
func RefID(raw string) (uuid.UUID, bool) {
	if !IsRef(raw) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw[len(RefPrefix):])
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// Ref builds a reference from an id — the shape the settings screen hands back
// to the node panel after "перенести в секрет".
func Ref(id uuid.UUID) string {
	return RefPrefix + id.String()
}
