package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

const mailOAuthApplicationColumns = `provider, client_id, client_secret, redirect_url, authorize_url,
	token_url, scopes, updated_by, updated_at`

// mailOAuthApplicationRecord is one row of mail_oauth_applications. The secret
// column is nullable: NULL means nothing is stored, which is a different fact
// from an empty string that somebody saved.
type mailOAuthApplicationRecord struct {
	Provider     string    `db:"provider"`
	ClientID     string    `db:"client_id"`
	ClientSecret *string   `db:"client_secret"`
	RedirectURL  string    `db:"redirect_url"`
	AuthorizeURL string    `db:"authorize_url"`
	TokenURL     string    `db:"token_url"`
	Scopes       []byte    `db:"scopes"`
	UpdatedBy    *string   `db:"updated_by"`
	UpdatedAt    time.Time `db:"updated_at"`
}

func (r *mailOAuthApplicationRecord) toEntity() (*maildom.OAuthApplication, error) {
	provider := maildom.Provider(r.Provider)
	if !provider.Valid() {
		return nil, fmt.Errorf("mail repo: mail_oauth_applications stores provider %q, which this build does not speak", r.Provider)
	}
	scopes, err := mailStrings(r.Scopes, "scopes")
	if err != nil {
		return nil, err
	}
	updatedBy, err := mailUUID(r.UpdatedBy, "updated_by")
	if err != nil {
		return nil, err
	}
	secret := ""
	if r.ClientSecret != nil {
		secret = *r.ClientSecret
	}
	return &maildom.OAuthApplication{
		Provider:      provider,
		ClientID:      r.ClientID,
		ClientSecret:  secret,
		HasCredential: secret != "",
		RedirectURL:   r.RedirectURL,
		AuthorizeURL:  r.AuthorizeURL,
		TokenURL:      r.TokenURL,
		Scopes:        scopes,
		UpdatedBy:     updatedBy,
		UpdatedAt:     r.UpdatedAt,
	}, nil
}

// ListOAuthApplications returns every provider's registration, ordered by
// provider so the settings screen renders the same order every time.
//
// Providers with no row are simply absent from the answer. That absence is the
// fact "not configured", and it is why the migration seeds nothing: a row nobody
// filled in would be indistinguishable from one deliberately left empty.
func (r *MailRepository) ListOAuthApplications(ctx context.Context) ([]*maildom.OAuthApplication, error) {
	var recs []mailOAuthApplicationRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailOAuthApplicationColumns+` FROM mail_oauth_applications
		ORDER BY provider`); err != nil {
		return nil, fmt.Errorf("mail repo: list oauth applications: %w", err)
	}
	out := make([]*maildom.OAuthApplication, 0, len(recs))
	for i := range recs {
		application, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, application)
	}
	return out, nil
}

// GetOAuthApplication returns one provider's registration including its sealed
// secret. An absent row reads as ErrNotFound, which the service turns into
// "this provider has no application" rather than into a failure: an installation
// that only uses app passwords never fills one in.
func (r *MailRepository) GetOAuthApplication(ctx context.Context, provider maildom.Provider) (*maildom.OAuthApplication, error) {
	var rec mailOAuthApplicationRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+mailOAuthApplicationColumns+` FROM mail_oauth_applications WHERE provider = $1`,
		string(provider))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get oauth application: %w", err)
	}
	return rec.toEntity()
}

// PutOAuthApplication writes one provider's registration, inserting the row on
// the first save. A nil ClientSecret keeps the stored one: the form cannot read
// the secret back, so "leave it alone" has to arrive as a nil rather than as an
// empty string that would mean "erase it".
//
// One statement, so two admins saving the same provider at once cannot each
// read a row the other has already replaced.
func (r *MailRepository) PutOAuthApplication(ctx context.Context, w maildom.OAuthApplicationWrite) (*maildom.OAuthApplication, error) {
	if !w.Provider.Valid() {
		return nil, maildom.ErrProviderInvalid
	}
	var rec mailOAuthApplicationRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_oauth_applications
			(provider, client_id, client_secret, redirect_url, authorize_url, token_url, scopes, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
		ON CONFLICT (provider) DO UPDATE SET
			client_id = EXCLUDED.client_id,
			client_secret = COALESCE(EXCLUDED.client_secret, mail_oauth_applications.client_secret),
			redirect_url = EXCLUDED.redirect_url,
			authorize_url = EXCLUDED.authorize_url,
			token_url = EXCLUDED.token_url,
			scopes = EXCLUDED.scopes,
			updated_by = EXCLUDED.updated_by,
			updated_at = now()
		RETURNING `+mailOAuthApplicationColumns,
		string(w.Provider), w.ClientID, w.ClientSecret, w.RedirectURL, w.AuthorizeURL,
		w.TokenURL, jsonStrings(w.Scopes), mailUUIDOrNil(w.UpdatedBy)).StructScan(&rec)
	if err != nil {
		return nil, fmt.Errorf("mail repo: put oauth application: %w", err)
	}
	return rec.toEntity()
}

// DeleteOAuthApplication removes one provider's registration, which is how a
// tenant switches its mailboxes back to app passwords. An absent row reads as
// ErrNotFound rather than as a success: the caller is about to tell someone that
// something was removed.
func (r *MailRepository) DeleteOAuthApplication(ctx context.Context, provider maildom.Provider) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM mail_oauth_applications WHERE provider = $1`,
		string(provider))
	if err != nil {
		return fmt.Errorf("mail repo: delete oauth application: %w", err)
	}
	affected, err := mailRowsAffected(res, "delete oauth application")
	if err != nil {
		return err
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}
