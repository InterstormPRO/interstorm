// Package mailsvc implements maildom.Service: the team mailboxes a project reads,
// the sync pass that turns IMAP letters into threads, the triage machine, the
// lazy body fetch and the send ledger.
//
// Two things shape every file here. The mailbox's credential is sealed on the way
// in and dropped on the way out: no value this package returns carries a password
// or a token, because a mailbox list is rendered on a screen many people can see.
// And the provider is never contacted by a write that only stores configuration:
// saving a mailbox must work while its provider is down, which is why the
// connection belongs to Test and to the worker's pass rather than to Create.
package mailsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// Transport is one mailbox's mail surface. mbx.Transport is the production
// answer; the service's tests substitute a fake that needs no network.
type Transport = mbx.Transport

// Connector opens that transport for one mailbox's configuration. Keeping it an
// interface is what lets the service be tested without a server, and lets a
// provider REST API (Graph, Gmail) arrive as a second implementation without
// touching a thread-matching line.
type Connector interface {
	Connect(cfg mbx.Config) (Transport, error)
}

// imapConnector is the production Connector. mbx.New only fills the profile's
// defaults and never contacts the provider, so this cannot fail on the network.
type imapConnector struct{}

func (imapConnector) Connect(cfg mbx.Config) (Transport, error) { return mbx.New(cfg) }

// Limits one pass and one send works to. They are constants rather than settings
// because a value nobody has measured is a knob, and a knob an operator cannot
// reason about is worse than a documented ceiling.
const (
	// pageSize is how many letters one FetchPage asks for: the platform's default,
	// which is sized for a support mailbox's inbox.
	pageSize = mbx.DefaultPageSize
	// maxPagesPerPass bounds one sync pass at pageSize * maxPagesPerPass letters.
	// A first sync of a full mailbox is a lot of IMAP, and one tick should not own
	// a connection for an hour: the cursor is written after every page, so the
	// next pass continues where this one stopped.
	maxPagesPerPass = 25
	// maxSendAttempts is when the ledger stops retrying a letter and leaves it
	// 'failed' for someone to read. More than this mails a client on a mistake
	// that was never going to fix itself.
	maxSendAttempts = 4
	// renewMargin is how early an oauth access token is replaced, so a pass that
	// starts on the last minute of a token does not fail halfway through.
	renewMargin = time.Minute
	// errorDetailMax bounds the provider sentence stored in last_error. A server's
	// whole rejection page is not a column's worth of information.
	errorDetailMax = 500
)

// Backoff is the retry ladder a failing mailbox is pushed along: 30s, 1m, 5m, 15m.
// It starts well inside the worker's tick so a one-off network blip is invisible,
// and stops short of an hour so a frozen credential is noticed the same day.
var Backoff = []time.Duration{
	30 * time.Second,
	time.Minute,
	5 * time.Minute,
	15 * time.Minute,
}

// NextAttempt returns when a mailbox that has failed failures passes in a row may
// be tried again. The ladder's last rung is the floor: past four failures the
// mailbox is retried every fifteen minutes forever, which is what keeps a provider
// that was down over a weekend from being abandoned.
func NextAttempt(now time.Time, failures int) time.Time {
	if failures < 1 {
		failures = 1
	}
	index := failures - 1
	if index >= len(Backoff) {
		index = len(Backoff) - 1
	}
	return now.Add(Backoff[index])
}

// Service is the concrete maildom.Service.
type Service struct {
	repo maildom.Repository
	enc  *secret.Encryptor
	mail Connector
	// hosts is the operator's list of mail hosts that may resolve to a private
	// address: where a self-hosted Exchange or Postfix lives on the same network.
	hosts *netguard.PrivateHosts
	log   *slog.Logger
	// publisher tells a project's open screens what arrived and what changed. Nil is
	// a working service with nobody listening — see WithPublisher.
	publisher eventPublisher
	// tasks is the board a request becomes work on, and publicURL the address the
	// link written into that work points at. Both are optional: a service without a
	// task creator serves every route except the thread screen's "create a task",
	// which answers an error rather than linking nothing.
	tasks     TaskCreator
	publicURL string
}

// New returns a mail service. enc may be nil, which stores credentials in the
// clear — the same fallback every other connector uses on an installation that
// has no ENCRYPTION_KEY. connector may be nil, which means the IMAP/SMTP client.
func New(repo maildom.Repository, enc *secret.Encryptor) *Service {
	return &Service{repo: repo, enc: enc, mail: imapConnector{}, log: slog.Default()}
}

// WithConnector replaces the transport factory; the tests use it to answer from a
// fake server.
func (s *Service) WithConnector(connector Connector) *Service {
	if connector != nil {
		s.mail = connector
	}
	return s
}

// WithPrivateHosts allows the listed mail hosts to resolve inward.
func (s *Service) WithPrivateHosts(hosts *netguard.PrivateHosts) *Service {
	s.hosts = hosts
	return s
}

// WithLogger sets the logger the pass and the send warn through.
func (s *Service) WithLogger(log *slog.Logger) *Service {
	if log != nil {
		s.log = log
	}
	return s
}

var _ maildom.Service = (*Service)(nil)

// Mailboxes -------------------------------------------------------------------

// ListMailboxes returns one project's mailboxes and the workspace-wide ones. The
// workspace rows are included because a mailbox scoped to nothing is meant to be
// readable from anywhere; a project's list never widens to another project's.
func (s *Service) ListMailboxes(ctx context.Context, projectID uuid.UUID) ([]*maildom.Mailbox, error) {
	out := make([]*maildom.Mailbox, 0, 4)
	own, err := s.repo.ListMailboxes(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out = append(out, hideMailboxes(own)...)
	if projectID != uuid.Nil {
		workspace, err := s.repo.ListWorkspaceMailboxes(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, hideMailboxes(workspace)...)
	}
	return out, nil
}

// GetMailbox returns one mailbox without its credential.
func (s *Service) GetMailbox(ctx context.Context, id uuid.UUID) (*maildom.Mailbox, error) {
	mailbox, err := s.repo.GetMailbox(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	return hideMailbox(mailbox), nil
}

// CreateMailbox validates the settings dialog's answer, seals the credential and
// stores the row. It does not contact the provider: the block has a "check"
// button for that, and a save that fails because Microsoft is having an afternoon
// is a save nobody can finish.
func (s *Service) CreateMailbox(ctx context.Context, in maildom.CreateMailboxInput) (*maildom.Mailbox, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, err
	}
	if !in.Provider.Valid() {
		return nil, maildom.ErrProviderInvalid
	}
	profile, ok := mbx.ProfileFor(string(in.Provider))
	if !ok {
		return nil, maildom.ErrProviderInvalid
	}
	// The application is only read for a mailbox that needs it: an unreadable
	// secret on the OAuth registration must not stop an app-password mailbox from
	// being saved.
	var app mbx.OAuthApplication
	if in.AuthKind == maildom.AuthOAuth {
		if app, err = s.oauthApplication(ctx, in.Provider); err != nil {
			return nil, err
		}
	}
	authKind := in.AuthKind
	if authKind == "" {
		// The first kind the profile offers is the one its provider expects: an
		// app password on Yandex and VK, a token on a Microsoft tenant that has
		// switched basic authentication off.
		accepted := profile.AcceptedAuthKinds(app)
		if len(accepted) == 0 {
			return nil, maildom.ErrAuthKindInvalid
		}
		authKind = maildom.AuthKind(accepted[0])
	}
	if !authKind.Valid() {
		return nil, maildom.ErrAuthKindInvalid
	}
	if authKind == maildom.AuthOAuth && !slices.Contains(profile.AcceptedAuthKinds(app), mbx.AuthKindOAuth) {
		// Offering a consent flow that cannot complete is worse than refusing the
		// kind and saying what is missing.
		return nil, fmt.Errorf("%w: %s", maildom.ErrOAuthNotConfigured, profile.Label)
	}

	imapHost := strings.TrimSpace(in.ImapHost)
	smtpHost := strings.TrimSpace(in.SmtpHost)
	if imapHost == "" && profile.ImapHost == "" {
		return nil, maildom.ErrHostRequired
	}
	if smtpHost == "" && profile.SmtpHost == "" {
		return nil, maildom.ErrHostRequired
	}
	folders, err := normalizeFolders(in.Folders)
	if err != nil {
		return nil, err
	}
	if in.BodyWindow < 0 || in.BodyWindow > maildom.MaxBodyWindowDays {
		return nil, maildom.ErrBodyWindowInvalid
	}
	displayName, err := boundedText(in.DisplayName, maildom.MaxDisplayNameLength)
	if err != nil {
		return nil, fmt.Errorf("%w: the display name", err)
	}
	username, err := boundedText(strings.TrimSpace(in.Username), maildom.MaxEmailLength)
	if err != nil {
		return nil, fmt.Errorf("%w: the login", err)
	}
	if username == "" {
		username = email
	}

	credential := strings.TrimSpace(in.Credential)
	if credential == "" && authKind == maildom.AuthAppPassword {
		return nil, maildom.ErrCredentialRequired
	}
	sealed, expiresAt, err := s.sealCredential(credential)
	if err != nil {
		return nil, err
	}

	created, err := s.repo.CreateMailbox(ctx, maildom.MailboxWrite{
		ProjectID:        in.ProjectID,
		Provider:         in.Provider,
		Email:            email,
		DisplayName:      displayName,
		AuthKind:         authKind,
		ImapHost:         imapHost,
		ImapPort:         in.ImapPort,
		SmtpHost:         smtpHost,
		SmtpPort:         in.SmtpPort,
		Username:         username,
		CredentialSecret: &sealed,
		TokenExpiresAt:   expiresAt,
		Folders:          folders,
		BodyWindowDays:   in.BodyWindow,
		AllowSend:        in.AllowSend,
		Status:           maildom.MailboxActive,
	}, in.CreatedBy)
	if err != nil {
		return nil, err
	}
	// Announced, because the settings block is open on another screen while a
	// colleague connects a mailbox, and a row that appears there without a word looks
	// like the save was ignored.
	s.emitMailbox(ctx, created, "created", nil)
	return hideMailbox(created), nil
}

// UpdateMailbox merges the edit into the stored row. The provider cannot change:
// a different provider is a different mailbox, with a different set of hosts and a
// credential that means something else.
func (s *Service) UpdateMailbox(ctx context.Context, id uuid.UUID, in maildom.UpdateMailboxInput) (*maildom.Mailbox, error) {
	current, err := s.repo.GetMailbox(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	w := maildom.MailboxWrite{
		ProjectID:      current.ProjectID,
		Provider:       current.Provider,
		Email:          current.Email,
		DisplayName:    current.DisplayName,
		AuthKind:       current.AuthKind,
		ImapHost:       current.ImapHost,
		ImapPort:       current.ImapPort,
		SmtpHost:       current.SmtpHost,
		SmtpPort:       current.SmtpPort,
		Username:       current.Username,
		TokenExpiresAt: current.TokenExpiresAt,
		Folders:        current.Folders,
		BodyWindowDays: current.BodyWindowDays,
		AllowSend:      current.AllowSend,
		Status:         current.Status,
	}
	if in.Email != nil {
		email, err := normalizeEmail(*in.Email)
		if err != nil {
			return nil, err
		}
		w.Email = email
		if w.Username == "" || w.Username == current.Email {
			// A login that was only the address follows it; anything the operator
			// typed by hand stays.
			w.Username = email
		}
	}
	if in.DisplayName != nil {
		name, err := boundedText(*in.DisplayName, maildom.MaxDisplayNameLength)
		if err != nil {
			return nil, fmt.Errorf("%w: the display name", err)
		}
		w.DisplayName = name
	}
	if in.Username != nil {
		username, err := boundedText(*in.Username, maildom.MaxEmailLength)
		if err != nil {
			return nil, fmt.Errorf("%w: the login", err)
		}
		w.Username = username
	}
	if in.AuthKind != nil {
		if !in.AuthKind.Valid() {
			return nil, maildom.ErrAuthKindInvalid
		}
		if *in.AuthKind == maildom.AuthOAuth {
			app, err := s.oauthApplication(ctx, current.Provider)
			if err != nil {
				return nil, err
			}
			profile := mbx.ResolveProfile(string(current.Provider))
			if !slices.Contains(profile.AcceptedAuthKinds(app), mbx.AuthKindOAuth) {
				return nil, fmt.Errorf("%w: %s", maildom.ErrOAuthNotConfigured, profile.Label)
			}
		}
		w.AuthKind = *in.AuthKind
	}
	if in.ImapHost != nil {
		w.ImapHost = strings.TrimSpace(*in.ImapHost)
	}
	if in.ImapPort != nil {
		w.ImapPort = *in.ImapPort
	}
	if in.SmtpHost != nil {
		w.SmtpHost = strings.TrimSpace(*in.SmtpHost)
	}
	if in.SmtpPort != nil {
		w.SmtpPort = *in.SmtpPort
	}
	if w.ImapHost == "" && mbx.ResolveProfile(string(w.Provider)).ImapHost == "" {
		return nil, maildom.ErrHostRequired
	}
	if w.SmtpHost == "" && mbx.ResolveProfile(string(w.Provider)).SmtpHost == "" {
		return nil, maildom.ErrHostRequired
	}
	if in.Folders != nil {
		folders, err := normalizeFolders(*in.Folders)
		if err != nil {
			return nil, err
		}
		w.Folders = folders
	}
	if in.BodyWindow != nil {
		if *in.BodyWindow < 0 || *in.BodyWindow > maildom.MaxBodyWindowDays {
			return nil, maildom.ErrBodyWindowInvalid
		}
		w.BodyWindowDays = *in.BodyWindow
	}
	if in.AllowSend != nil {
		w.AllowSend = *in.AllowSend
	}
	if in.Status != nil {
		if !in.Status.Valid() {
			return nil, maildom.ErrNotSendable
		}
		w.Status = *in.Status
	}
	if in.Credential != nil {
		credential := strings.TrimSpace(*in.Credential)
		if credential == "" && w.AuthKind == maildom.AuthAppPassword {
			return nil, maildom.ErrCredentialRequired
		}
		sealed, expiresAt, err := s.sealCredential(credential)
		if err != nil {
			return nil, err
		}
		w.CredentialSecret = &sealed
		w.TokenExpiresAt = expiresAt
		// A credential that was rejected is what froze the mailbox; a new one is
		// the reason to try again now rather than on the next tick.
		if current.Status == maildom.MailboxFrozen {
			w.Status = maildom.MailboxActive
		}
	}

	updated, err := s.repo.UpdateMailbox(ctx, id, w)
	if err != nil {
		return nil, err
	}
	s.emitMailbox(ctx, updated, "updated", nil)
	return hideMailbox(updated), nil
}

// DeleteMailbox removes the mailbox and, through the schema's cascade, its threads,
// letters, attachments and ledger rows.
func (s *Service) DeleteMailbox(ctx context.Context, id uuid.UUID) error {
	// Read first: after the cascade there is no row to name the project the event has
	// to be delivered to, and a screen that keeps showing a mailbox nobody can delete
	// is worse than one extra read on a rare action.
	mailbox, err := s.repo.GetMailbox(ctx, id)
	if err != nil && !errors.Is(err, maildom.ErrNotFound) {
		return err
	}
	if err := s.repo.DeleteMailbox(ctx, id); err != nil {
		return maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	if mailbox != nil {
		s.emitMailbox(ctx, mailbox, "deleted", nil)
	}
	return nil
}

// SetMailboxStatus is the settings block's pause, resume and revoke.
func (s *Service) SetMailboxStatus(ctx context.Context, id uuid.UUID, status maildom.MailboxStatus) (*maildom.Mailbox, error) {
	if !status.Valid() {
		return nil, maildom.ErrStatusInvalid
	}
	if err := s.repo.SetMailboxStatus(ctx, id, status); err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	mailbox, err := s.repo.GetMailbox(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	s.emitMailbox(ctx, mailbox, "updated", nil)
	return hideMailbox(mailbox), nil
}

// Test connects and reports what the credential can do. A refused connection is
// the answer rather than an error: "the tenant has SMTP AUTH switched off" is what
// the screen has to show, and a 500 would hide it.
func (s *Service) Test(ctx context.Context, id uuid.UUID) (*maildom.TestResult, error) {
	mailbox, err := s.repo.GetMailbox(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	transport, err := s.connect(ctx, mailbox)
	if err != nil {
		return &maildom.TestResult{Error: describe(err)}, nil
	}
	defer func() { _ = transport.Close() }()

	info, err := transport.Probe(ctx)
	if err != nil {
		return &maildom.TestResult{Error: describe(err)}, nil
	}
	return &maildom.TestResult{
		OK:         true,
		Folders:    info.Folders,
		SendReady:  info.SMTPReady,
		SendDetail: info.SMTPDetail,
	}, nil
}

// connect opens the transport one mailbox row describes, with its credential
// already unsealed and, for an oauth mailbox, renewed if it is about to expire.
func (s *Service) connect(ctx context.Context, mailbox *maildom.Mailbox) (Transport, error) {
	if mailbox.Status == maildom.MailboxRevoked {
		return nil, maildom.ErrMailboxRevoked
	}
	var app mbx.OAuthApplication
	if mailbox.AuthKind == maildom.AuthOAuth {
		var err error
		if app, err = s.oauthApplication(ctx, mailbox.Provider); err != nil {
			return nil, err
		}
	}
	credential, err := s.credential(ctx, mailbox, app)
	if err != nil {
		return nil, err
	}
	return s.mail.Connect(mbx.Config{
		Provider:            string(mailbox.Provider),
		Email:               mailbox.Email,
		DisplayName:         mailbox.DisplayName,
		AuthKind:            string(mailbox.AuthKind),
		Username:            mailbox.Username,
		Secret:              credential,
		ImapHost:            mailbox.ImapHost,
		ImapPort:            mailbox.ImapPort,
		SmtpHost:            mailbox.SmtpHost,
		SmtpPort:            mailbox.SmtpPort,
		Folders:             mailbox.Folders,
		OAuth:               app,
		AllowedPrivateHosts: s.hosts,
	})
}

// primaryFolder is the folder a pass walks. mail_messages is keyed on
// (mailbox_id, uid) and the mailbox carries one cursor, so the stored model
// describes one folder: the first configured one, which is INBOX for every
// mailbox the dialog creates. The rest of Folders is stored and probed, and waits
// for the slice that gives each folder its own cursor and its own UID space.
func primaryFolder(mailbox *maildom.Mailbox) string {
	if len(mailbox.Folders) == 0 {
		return mbx.InboxFolder
	}
	if folder := strings.TrimSpace(mailbox.Folders[0]); folder != "" {
		return folder
	}
	return mbx.InboxFolder
}

// OAuth applications ----------------------------------------------------------

// ListOAuthApplications returns every provider's registration with its secret
// dropped. A provider missing from the answer is the screen's "not configured":
// there are no seeded empty rows to tell apart from a filled-in one.
func (s *Service) ListOAuthApplications(ctx context.Context) ([]*maildom.OAuthApplication, error) {
	applications, err := s.repo.ListOAuthApplications(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*maildom.OAuthApplication, 0, len(applications))
	for _, application := range applications {
		out = append(out, hideOAuthApplication(application))
	}
	return out, nil
}

// PutOAuthApplication writes one provider's registration. Only an administrator
// reaches it through the router: these are the endpoints and the secret the server
// sends the browser to, so they are configuration rather than content.
func (s *Service) PutOAuthApplication(ctx context.Context, in maildom.OAuthApplicationInput) (*maildom.OAuthApplication, error) {
	if !in.Provider.Valid() {
		return nil, maildom.ErrProviderInvalid
	}
	clientID, err := boundedText(in.ClientID, 500)
	if err != nil {
		return nil, err
	}
	if clientID == "" {
		// Saving a registration without the id it is keyed on would produce a row
		// that reads as configured and cannot exchange anything. Turning the
		// consent flow off is DeleteOAuthApplication's job, and clearing the secret
		// is what the form does when the tenant removes the app at the provider.
		return nil, maildom.ErrOAuthApplicationInvalid
	}
	redirectURL, err := normalizeRedirectURL(in.RedirectURL)
	if err != nil {
		return nil, err
	}
	if in.AuthorizeURL != "" || in.TokenURL != "" {
		// An override has to be a usable URL, not a word: a wrong token endpoint is
		// an outage that reads exactly like a wrong password.
		for _, endpoint := range []string{in.AuthorizeURL, in.TokenURL} {
			if strings.TrimSpace(endpoint) == "" {
				continue
			}
			parsed, err := url.Parse(strings.TrimSpace(endpoint))
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
				return nil, maildom.ErrOAuthApplicationInvalid
			}
		}
	}
	w := maildom.OAuthApplicationWrite{
		Provider:     in.Provider,
		ClientID:     clientID,
		RedirectURL:  redirectURL,
		AuthorizeURL: strings.TrimSpace(in.AuthorizeURL),
		TokenURL:     strings.TrimSpace(in.TokenURL),
		Scopes:       normalizeScopes(in.Scopes),
		UpdatedBy:    in.UpdatedBy,
	}
	if in.ClientSecret != nil {
		clientSecret := strings.TrimSpace(*in.ClientSecret)
		if clientSecret != "" {
			sealed, err := s.seal(clientSecret)
			if err != nil {
				return nil, err
			}
			w.ClientSecret = &sealed
		} else {
			// An empty secret is a decision to erase the stored one, which turns
			// the consent flow off while the client id stays visible for the next
			// person who registers one.
			empty := ""
			w.ClientSecret = &empty
		}
	}
	stored, err := s.repo.PutOAuthApplication(ctx, w)
	if err != nil {
		return nil, err
	}
	return hideOAuthApplication(stored), nil
}

// DeleteOAuthApplication removes one provider's registration. Removing one that was
// never written answers with the same sentence the connect dialog shows for it, because
// that is the fact: this installation has no application for the provider.
func (s *Service) DeleteOAuthApplication(ctx context.Context, provider maildom.Provider) error {
	if !provider.Valid() {
		return maildom.ErrProviderInvalid
	}
	if err := s.repo.DeleteOAuthApplication(ctx, provider); err != nil {
		return maildom.AsNotFound(err, maildom.ErrOAuthNotConfigured)
	}
	return nil
}

// OAuthStatuses is the connect dialog's view: which providers can offer a consent
// flow on this installation. A provider is ready only when it has both halves —
// an application registered here and endpoints this build knows — because a
// consent button that cannot complete is a support ticket.
func (s *Service) OAuthStatuses(ctx context.Context) (map[maildom.Provider]bool, error) {
	applications, err := s.repo.ListOAuthApplications(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make(map[maildom.Provider]bool, len(maildom.Providers))
	for _, provider := range maildom.Providers {
		statuses[provider] = false
	}
	for _, application := range applications {
		profile, ok := mbx.ProfileFor(string(application.Provider))
		if !ok {
			continue
		}
		statuses[application.Provider] = application.ClientID != "" && application.HasCredential &&
			!profile.Endpoints(platformApplication(application)).Empty()
	}
	return statuses, nil
}

// oauthApplication reads one provider's registration with its secret unsealed. An
// absent row is not an error: it is the fact "this installation registered
// nothing", and the caller decides whether that blocks it.
func (s *Service) oauthApplication(ctx context.Context, provider maildom.Provider) (mbx.OAuthApplication, error) {
	stored, err := s.repo.GetOAuthApplication(ctx, provider)
	if errors.Is(err, maildom.ErrNotFound) {
		return mbx.OAuthApplication{}, nil
	}
	if err != nil {
		return mbx.OAuthApplication{}, err
	}
	clientSecret, err := s.open(stored.ClientSecret)
	if err != nil {
		return mbx.OAuthApplication{}, err
	}
	return mbx.OAuthApplication{
		ClientID:     stored.ClientID,
		ClientSecret: clientSecret,
		RedirectURL:  stored.RedirectURL,
		AuthorizeURL: stored.AuthorizeURL,
		TokenURL:     stored.TokenURL,
		// The platform takes the scopes as one space-separated line because that is
		// what goes into the consent query; the row keeps a list so the form can
		// show and edit them one by one.
		Scopes: strings.Join(stored.Scopes, " "),
	}, nil
}

// platformApplication is a stored registration as the platform wants it, with the
// secret left out: the endpoint lookup never needs it.
func platformApplication(app *maildom.OAuthApplication) mbx.OAuthApplication {
	return mbx.OAuthApplication{
		ClientID:     app.ClientID,
		RedirectURL:  app.RedirectURL,
		AuthorizeURL: app.AuthorizeURL,
		TokenURL:     app.TokenURL,
		Scopes:       strings.Join(app.Scopes, " "),
	}
}

// Credentials -----------------------------------------------------------------

// credentialBlob is what an oauth mailbox's sealed field holds. A bare access
// token is also accepted, which is how a mailbox is connected by pasting one
// before there is a callback route; a token that expires then simply has to be
// pasted again, and the settings block says so through the test button.
type credentialBlob struct {
	AccessToken  string     `json:"access_token"`
	RefreshToken string     `json:"refresh_token,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

// sealCredential encrypts a credential for storage and reports the expiry an
// oauth blob carries, which is what the row's token_expires_at shows.
func (s *Service) sealCredential(credential string) (string, *time.Time, error) {
	if credential == "" {
		return "", nil, nil
	}
	blob, isBlob := parseCredential(credential)
	if isBlob && blob.AccessToken == "" {
		return "", nil, errors.New("mail: the pasted token has no access token in it")
	}
	sealed, err := s.seal(credential)
	if err != nil {
		return "", nil, err
	}
	if isBlob {
		return sealed, blob.ExpiresAt, nil
	}
	return sealed, nil, nil
}

// credential returns what to authenticate a mailbox with: the sealed value opened,
// and for an oauth row the access token inside its blob, renewed first when the
// blob has a refresh token and the expiry is close.
//
// A token that cannot be renewed is handed back as it is rather than reported as a
// failure: the connection then fails the way the provider says it should, and the
// worker reads that as a credential failure and freezes the mailbox, which is the
// outcome a person can act on. The one error raised here is a blob the key will not
// open, which is a changed ENCRYPTION_KEY and needs the credential entered again.
func (s *Service) credential(ctx context.Context, mailbox *maildom.Mailbox, app mbx.OAuthApplication) (string, error) {
	if mailbox.CredentialSecret == "" {
		return "", nil
	}
	plaintext, err := s.open(mailbox.CredentialSecret)
	if err != nil {
		return "", err
	}
	blob, isBlob := parseCredential(plaintext)
	if !isBlob {
		// A pasted bare token: what the settings block accepts before there is a
		// callback route, and what an app password always is.
		return plaintext, nil
	}
	expiresAt := blob.ExpiresAt
	if expiresAt == nil {
		expiresAt = mailbox.TokenExpiresAt
	}
	if blob.RefreshToken == "" || app.ClientID == "" ||
		(expiresAt == nil || time.Now().Add(renewMargin).Before(*expiresAt)) {
		return blob.AccessToken, nil
	}

	endpoint, ok := mbx.TokenEndpointFor(mbx.ResolveProfile(string(mailbox.Provider)), app, s.hosts)
	if !ok {
		return blob.AccessToken, nil
	}
	token, err := mbx.Refresh(ctx, endpoint, blob.RefreshToken)
	if err != nil {
		return "", fmt.Errorf("%w: %v", mbx.ErrAuth, err)
	}
	refreshToken := blob.RefreshToken
	if token.RefreshToken != "" {
		// A provider that rotates its refresh tokens hands back a new one and
		// invalidates the old; keeping the stale one would freeze the mailbox on
		// the next pass.
		refreshToken = token.RefreshToken
	}
	var renewedUntil *time.Time
	if !token.Expiry.IsZero() {
		at := token.Expiry
		renewedUntil = &at
	}
	renewed, err := json.Marshal(credentialBlob{
		AccessToken:  token.AccessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    renewedUntil,
	})
	if err != nil {
		return "", fmt.Errorf("mail: encode the renewed token: %w", err)
	}
	sealed, err := s.seal(string(renewed))
	if err != nil {
		return "", err
	}
	if err := s.repo.StoreCredential(ctx, mailbox.ID, sealed, renewedUntil); err != nil {
		// The token works for this pass either way; losing the write means the next
		// one refreshes again, which is noise rather than failure.
		s.log.Warn("mail: store renewed token", "mailbox_id", mailbox.ID, "err", err)
	}
	mailbox.TokenExpiresAt = renewedUntil
	return token.AccessToken, nil
}

// parseCredential reads a stored credential, telling the caller whether it was a
// blob or a bare token. Anything that does not start as a JSON object is the
// token itself: a person pasting one from a provider's page pastes the token.
func parseCredential(credential string) (credentialBlob, bool) {
	trimmed := strings.TrimSpace(credential)
	if !strings.HasPrefix(trimmed, "{") {
		return credentialBlob{AccessToken: trimmed}, false
	}
	var blob credentialBlob
	if err := json.Unmarshal([]byte(trimmed), &blob); err != nil {
		return credentialBlob{AccessToken: trimmed}, false
	}
	return blob, true
}

// seal encrypts a credential for storage.
func (s *Service) seal(plaintext string) (string, error) {
	if s.enc == nil || plaintext == "" {
		return plaintext, nil
	}
	sealed, err := s.enc.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("mail: seal credential: %w", err)
	}
	return sealed, nil
}

// open decrypts a stored credential. A value that will not decrypt is
// ErrCredentialUnreadable rather than a wrong password: the row is fine, the key
// changed under it, and the person has to enter the credential again.
func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.enc == nil {
		return sealed, nil
	}
	plaintext, err := s.enc.Decrypt(sealed)
	if err != nil {
		return "", maildom.ErrCredentialUnreadable
	}
	return plaintext, nil
}

// Validation ------------------------------------------------------------------

// normalizeEmail refuses what cannot be logged into or sent from and folds the
// address to lower case: the unique index compares lower(email), and storing the
// same address two ways would let one mailbox be connected twice.
func normalizeEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", maildom.ErrEmailRequired
	}
	if len(trimmed) > maildom.MaxEmailLength || strings.ContainsAny(trimmed, " \t") {
		return "", maildom.ErrEmailInvalid
	}
	address, err := mail.ParseAddress(trimmed)
	if err != nil || address.Address != trimmed || !strings.Contains(address.Address, "@") {
		return "", maildom.ErrEmailInvalid
	}
	// A domain with no dot cannot resolve, and the local part is what the provider
	// authenticates.
	if _, after, found := strings.Cut(address.Address, "@"); !found || !strings.Contains(after, ".") {
		return "", maildom.ErrEmailInvalid
	}
	return strings.ToLower(address.Address), nil
}

// normalizeFolders trims, drops blanks and keeps the order, because the first
// entry is the folder a pass walks. Empty means the default, not none: a mailbox
// that reads no folder is a mailbox that does nothing.
func normalizeFolders(in []string) ([]string, error) {
	out := make([]string, 0, len(in)+1)
	seen := make(map[string]struct{}, len(in)+1)
	for _, folder := range in {
		trimmed := strings.TrimSpace(folder)
		if trimmed == "" {
			continue
		}
		if _, duplicate := seen[trimmed]; duplicate {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return []string{mbx.InboxFolder}, nil
	}
	return out, nil
}

// normalizeScopes folds a scope list into unique, non-empty entries.
func normalizeScopes(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, scope := range in {
		for _, part := range strings.Fields(scope) {
			if _, duplicate := seen[part]; duplicate {
				continue
			}
			seen[part] = struct{}{}
			out = append(out, part)
		}
	}
	return out
}

// normalizeRedirectURL checks the one field that has to match the provider's
// registration character for character.
func normalizeRedirectURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", maildom.ErrOAuthApplicationInvalid
	}
	return trimmed, nil
}

// boundedText trims a field and caps its length. The screen caps it too, and the
// server has to as well: everything stored is shown again somewhere.
func boundedText(raw string, max int) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > max {
		return "", maildom.ErrTextTooLong
	}
	return trimmed, nil
}

// describe is the sentence a failure becomes in the UI and in last_error. The
// platform's errors already carry the provider's own words; what is added here is
// the sentence's meaning, and what is cut is a server's whole response page. The cap
// is counted in runes, because a provider that answers in Cyrillic is the normal case
// here and a byte cut would end the sentence in a fragment no renderer can show.
func describe(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	runes := []rune(message)
	if len(runes) > errorDetailMax {
		message = string(runes[:errorDetailMax]) + "…"
	}
	return message
}

// isAddressUsable reports whether an address can be mailed at all. It leans on the
// standard parser rather than a regular expression, because RFC 5322 is not a
// regular language. Deliberately no DNS lookup: whether a domain receives mail is
// the provider's answer to know, and a mailbox whose network cannot ask would
// refuse letters that would have been delivered.
func isAddressUsable(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maildom.MaxEmailLength {
		return false
	}
	address, err := mail.ParseAddress(trimmed)
	return err == nil && strings.Contains(address.Address, "@")
}

// addressList trims a recipient list, drops blanks and refuses nothing: whether a
// letter is addressed well enough to mail is isAddressUsable's question, asked once
// per entry by the caller that has to answer with an error.
func addressList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// hideMailbox drops the sealed credential from a value about to leave the process.
// HasCredential is what the edit form shows instead: it cannot read the password
// back, and an empty field that means "unchanged" is the only honest form.
func hideMailbox(mailbox *maildom.Mailbox) *maildom.Mailbox {
	if mailbox == nil {
		return nil
	}
	out := *mailbox
	out.CredentialSecret = ""
	return &out
}

func hideMailboxes(mailboxes []*maildom.Mailbox) []*maildom.Mailbox {
	out := make([]*maildom.Mailbox, 0, len(mailboxes))
	for _, mailbox := range mailboxes {
		out = append(out, hideMailbox(mailbox))
	}
	return out
}

// hideOAuthApplication is hideMailbox's registration counterpart.
func hideOAuthApplication(app *maildom.OAuthApplication) *maildom.OAuthApplication {
	if app == nil {
		return nil
	}
	out := *app
	out.HasCredential = out.ClientSecret != ""
	out.ClientSecret = ""
	return &out
}
