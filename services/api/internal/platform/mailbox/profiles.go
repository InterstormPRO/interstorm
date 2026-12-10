package mailbox

import "time"

// Provider identifiers, as stored in mail_mailboxes.provider. The column carries
// no CHECK: the set of providers is this build's business, and a repository that
// refuses a provider it cannot speak with a message naming the row beats a
// constraint that turns a downgrade into a stuck migration.
const (
	ProviderO365        = "o365"
	ProviderYandex360   = "yandex360"
	ProviderVKWorkspace = "vk_workspace"
	ProviderGeneric     = "generic"
)

// Credential kinds, as stored in mail_mailboxes.auth_kind. An app password is
// what a Yandex 360 or VK WorkSpace mailbox is read with; oauth is what a
// Microsoft 365 tenant uses, because its tenants switch basic authentication off.
const (
	AuthKindOAuth       = "oauth"
	AuthKindAppPassword = "app_password"
)

// Ports. IMAP is 993, TLS from the first byte; SMTP SUBMISSION is 587 with
// STARTTLS or 465 with implicit TLS. Port 25 is not used anywhere: it is closed
// on residential and cloud networks alike, and a submission server would refuse a
// relay from it anyway.
const (
	DefaultImapPort       = 993
	DefaultSubmissionPort = 587
	ImplicitTLSPort       = 465
)

// DefaultTimeout bounds one command round trip when a profile does not say.
const DefaultTimeout = 60 * time.Second

// OAuthEndpoints is where a provider's consent screen and token live, and the
// scopes a mailbox needs.
type OAuthEndpoints struct {
	AuthorizeURL string
	TokenURL     string
	// Scopes is the space-separated list asked for at consent: the IMAP and SMTP
	// rights of this mailbox plus offline_access. Without offline_access there is
	// no refresh token, and the mailbox stops working when the access token does.
	Scopes string
	// Host is the server an OAUTHBEARER token is bound to.
	Host string
}

// Empty reports whether nothing is known about this provider's OAuth.
func (e OAuthEndpoints) Empty() bool {
	return e.AuthorizeURL == "" || e.TokenURL == ""
}

// OAuthApplication is the application this installation registered at a
// provider, held in mail_oauth_applications (000129) and filled in through the
// settings screen. A self-hosted fork registers its own in Entra or Yandex,
// which is why the endpoints and the scopes can be entered there instead of
// being fixed in a profile.
//
// There is deliberately no environment-variable source for these values. A
// registration that lives only in a compose file reads as a broken feature
// until someone edits that file, and the person who connected the mailbox is
// the one who meets it.
type OAuthApplication struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// AuthorizeURL, TokenURL and Scopes override the profile's built-ins when the
	// installation set them, which is how a provider this build has no endpoints
	// for still gets an oauth mode.
	AuthorizeURL string
	TokenURL     string
	Scopes       string
}

// Configured reports whether a consent and an exchange can be attempted at all:
// without an application there is nothing to send the browser to and nothing to
// trade a code for.
func (a OAuthApplication) Configured() bool {
	return a.ClientID != "" && a.ClientSecret != ""
}

// Profile is one provider's mail endpoints and what it accepts.
type Profile struct {
	ID       string
	Label    string
	ImapHost string
	ImapPort int
	SmtpHost string
	SmtpPort int
	// AuthKinds lists the credential kinds the provider accepts, in the order the
	// settings dialog offers them.
	AuthKinds []string
	// Timeout bounds one command round trip. Providers differ enough that it is a
	// preset field: a tenant's first login can take longer than a cached one.
	Timeout time.Duration
	// OAuth is the provider's built-in consent endpoints. Empty means this build
	// does not know them, and the oauth kind is then refused rather than guessed:
	// a wrong token URL is an outage that reads exactly like a wrong password.
	OAuth OAuthEndpoints
	// KnownLimits is what the live-provider check found. It is shown next to the
	// failure it explains, because "authentication failed" on a Microsoft tenant
	// is very often "the tenant switched SMTP AUTH off".
	KnownLimits string
}

// Endpoints returns the endpoints in force for this profile: the installation's
// overrides first, then the provider's built-ins.
func (p Profile) Endpoints(app OAuthApplication) OAuthEndpoints {
	endpoints := p.OAuth
	if app.AuthorizeURL != "" {
		endpoints.AuthorizeURL = app.AuthorizeURL
	}
	if app.TokenURL != "" {
		endpoints.TokenURL = app.TokenURL
	}
	if app.Scopes != "" {
		endpoints.Scopes = app.Scopes
	}
	return endpoints
}

// AcceptedAuthKinds returns the credential kinds this profile can use on this
// installation: an oauth kind only while the provider's endpoints are known and
// an application is configured. That is what keeps a self-hosted fork from being
// offered a consent button that cannot complete.
func (p Profile) AcceptedAuthKinds(app OAuthApplication) []string {
	kinds := make([]string, 0, len(p.AuthKinds))
	for _, kind := range p.AuthKinds {
		if kind == AuthKindOAuth {
			if p.Endpoints(app).Empty() || !app.Configured() {
				continue
			}
		}
		kinds = append(kinds, kind)
	}
	return kinds
}

// profiles are the presets the settings dialog offers. The hosts and ports are
// the providers' own; a row may override them (mail_mailboxes.imap_host and
// smtp_host) for a server inside the installation's own network, which is the
// generic profile's whole purpose.
var profiles = []Profile{
	{
		ID:        ProviderO365,
		Label:     "Microsoft 365",
		ImapHost:  "outlook.office365.com",
		ImapPort:  DefaultImapPort,
		SmtpHost:  "smtp.office365.com",
		SmtpPort:  DefaultSubmissionPort,
		AuthKinds: []string{AuthKindOAuth, AuthKindAppPassword},
		Timeout:   90 * time.Second,
		OAuth: OAuthEndpoints{
			AuthorizeURL: "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
			TokenURL:     "https://login.microsoftonline.com/common/oauth2/v2.0/token",
			Scopes: "https://outlook.office.com/IMAP.AccessAsUser.All " +
				"https://outlook.office.com/SMTP.Send offline_access",
			Host: "outlook.office365.com",
		},
		KnownLimits: "SMTP AUTH is switched off by default in many tenants: sending is refused until an administrator turns it on for the mailbox.",
	},
	{
		ID:        ProviderYandex360,
		Label:     "Yandex 360 for Business",
		ImapHost:  "imap.yandex.ru",
		ImapPort:  DefaultImapPort,
		SmtpHost:  "smtp.yandex.ru",
		SmtpPort:  ImplicitTLSPort,
		AuthKinds: []string{AuthKindAppPassword, AuthKindOAuth},
		Timeout:   DefaultTimeout,
		// No built-in endpoints on purpose: Yandex's OAuth for mail is a separate
		// application registration, and guessing its scopes would produce a consent
		// screen that comes back with a token the mailbox cannot use. An
		// installation that registered one fills the endpoints in the settings
		// screen, which is where every provider's application lives.
		KnownLimits: "IMAP and SMTP have to be enabled for the account by the domain administrator; an app password is the credential that works.",
	},
	{
		ID:          ProviderVKWorkspace,
		Label:       "VK WorkSpace",
		ImapHost:    "imap.mail.ru",
		ImapPort:    DefaultImapPort,
		SmtpHost:    "smtp.mail.ru",
		SmtpPort:    ImplicitTLSPort,
		AuthKinds:   []string{AuthKindAppPassword},
		Timeout:     DefaultTimeout,
		KnownLimits: "An app password is required: the account password is not accepted, and the mailbox has to allow IMAP and SMTP for it.",
	},
	{
		ID:    ProviderGeneric,
		Label: "Other (IMAP/SMTP)",
		// No hosts: a server inside the installation's own network is whatever the
		// installation says it is.
		AuthKinds: []string{AuthKindAppPassword, AuthKindOAuth},
		Timeout:   DefaultTimeout,
	},
}

// Profiles returns the presets, in the order the dialog shows them.
func Profiles() []Profile {
	out := make([]Profile, len(profiles))
	copy(out, profiles)
	return out
}

// ProfileFor finds a profile by its id.
func ProfileFor(id string) (Profile, bool) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return Profile{}, false
}

// ResolveProfile is ProfileFor with the fallback: a provider this build does not
// recognise reads as the generic one, because the hosts on the row are what the
// connection uses and an unrecognised name must not stop the mailbox from working.
func ResolveProfile(provider string) Profile {
	if profile, ok := ProfileFor(provider); ok {
		return profile
	}
	profile, _ := ProfileFor(ProviderGeneric)
	return profile
}
