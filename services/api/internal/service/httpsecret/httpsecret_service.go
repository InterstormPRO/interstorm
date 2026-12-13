// Package httpsecretsvc implements httpsecretdom.Service: validation, at-rest
// sealing of each value, and the scoped resolution an automation node performs
// just before it builds an outbound request.
package httpsecretsvc

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// Service is the concrete httpsecretdom.Service.
type Service struct {
	repo httpsecretdom.Repository
	// enc seals every stored value; nil (ENCRYPTION_KEY unset) means plaintext,
	// exactly like the SQL and 1C connectors' own fallback.
	enc *secret.Encryptor
}

// New returns a secret-value service. enc may be nil.
func New(repo httpsecretdom.Repository, enc *secret.Encryptor) *Service {
	return &Service{repo: repo, enc: enc}
}

// compile-time assertion that this type implements the domain port.
var _ httpsecretdom.Service = (*Service)(nil)

// List returns every workspace-wide secret, without values.
func (s *Service) List(ctx context.Context) ([]*httpsecretdom.Value, error) {
	return s.repo.ListValues(ctx)
}

// ListForProject returns the workspace secrets and those the project owns,
// without values. This is what both the settings screen and the node's picker
// read.
func (s *Service) ListForProject(ctx context.Context, projectID uuid.UUID) ([]*httpsecretdom.Value, error) {
	return s.repo.ListValuesForProject(ctx, projectID)
}

// Get returns one secret's metadata, never its value.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*httpsecretdom.Value, error) {
	value, err := s.repo.GetValue(ctx, id)
	if err != nil {
		return nil, err
	}
	return hide(value), nil
}

// Create validates the input and stores the secret with its value sealed. Name
// uniqueness is left to the database's per-scope case-insensitive index.
func (s *Service) Create(ctx context.Context, in httpsecretdom.CreateInput) (*httpsecretdom.Value, error) {
	w := httpsecretdom.Write{ProjectID: in.ProjectID, Name: in.Name}
	if err := normalize(&w); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Value) == "" || utf8.RuneCountInString(in.Value) > httpsecretdom.MaxValueLength {
		return nil, httpsecretdom.ErrValueRequired
	}
	sealed, err := s.seal(in.Value)
	if err != nil {
		return nil, err
	}
	w.ValueSecret = &sealed

	created, err := s.repo.CreateValue(ctx, w, in.CreatedBy)
	if err != nil {
		return nil, err
	}
	return hide(created), nil
}

// Update applies the non-nil fields of in. A nil Value keeps the stored secret;
// a supplied one is sealed and replaces it.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in httpsecretdom.UpdateInput) (*httpsecretdom.Value, error) {
	current, err := s.repo.GetValue(ctx, id)
	if err != nil {
		return nil, err
	}

	w := httpsecretdom.Write{ProjectID: current.ProjectID, Name: current.Name}
	if in.Name != nil {
		w.Name = *in.Name
	}
	if err := normalize(&w); err != nil {
		return nil, err
	}
	if in.Value != nil {
		if strings.TrimSpace(*in.Value) == "" || utf8.RuneCountInString(*in.Value) > httpsecretdom.MaxValueLength {
			return nil, httpsecretdom.ErrValueRequired
		}
		sealed, err := s.seal(*in.Value)
		if err != nil {
			return nil, err
		}
		w.ValueSecret = &sealed
	}

	updated, err := s.repo.UpdateValue(ctx, id, w)
	if err != nil {
		return nil, err
	}
	return hide(updated), nil
}

// Delete removes one secret. A node left pointing at it fails its own step with
// "secret not found", which is the actionable message; nothing else is touched.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteValue(ctx, id)
}

// Resolve returns the plaintext value of one secret for one project.
//
// The scope check happens here rather than in the query so that a secret owned
// by another project and a secret that does not exist answer identically: the
// caller must not learn which ids exist elsewhere. The value is meant for one
// outbound request and nothing else — it must not be written to a run step, an
// activity entry or a log line.
func (s *Service) Resolve(ctx context.Context, projectID, id uuid.UUID) (string, error) {
	value, err := s.repo.GetValue(ctx, id)
	if err != nil {
		return "", err
	}
	if value.ProjectID != nil && *value.ProjectID != projectID {
		return "", httpsecretdom.ErrNotFound
	}
	return s.open(value.SecretValue)
}

// Available implements httpsecretdom.Service. It answers the scope question and
// nothing else: no decryption, no value, so the validation path cannot become a
// way to read a credential through an error message.
func (s *Service) Available(ctx context.Context, projectID, id uuid.UUID) error {
	value, err := s.repo.GetValue(ctx, id)
	if err != nil {
		return err
	}
	if value.ProjectID != nil && *value.ProjectID != projectID {
		return httpsecretdom.ErrNotFound
	}
	return nil
}

// seal encrypts a value for storage.
func (s *Service) seal(plaintext string) (string, error) {
	if s.enc == nil || plaintext == "" {
		return plaintext, nil
	}
	sealed, err := s.enc.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("http secret: seal value: %w", err)
	}
	return sealed, nil
}

// open decrypts a stored value. Ciphertext the current key cannot read is
// ErrValueUnreadable, which tells the operator to enter the value again.
func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.enc == nil {
		// A deployment without ENCRYPTION_KEY stores plaintext.
		return sealed, nil
	}
	plaintext, err := s.enc.Decrypt(sealed)
	if err != nil {
		return "", httpsecretdom.ErrValueUnreadable
	}
	return plaintext, nil
}

// hide strips the sealed value from a value heading out through an endpoint.
func hide(v *httpsecretdom.Value) *httpsecretdom.Value {
	if v == nil {
		return nil
	}
	out := *v
	out.SecretValue = ""
	return &out
}

// normalize trims the label and rejects what the form would reject later anyway.
func normalize(w *httpsecretdom.Write) error {
	w.Name = strings.TrimSpace(w.Name)
	if w.Name == "" || utf8.RuneCountInString(w.Name) > httpsecretdom.MaxNameLength {
		return httpsecretdom.ErrNameRequired
	}
	return nil
}
