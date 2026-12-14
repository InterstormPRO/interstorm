package mailbox

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestResolveProfile is the fallback the generic profile exists for: a provider this
// build does not recognise has to keep working, because the hosts on the row are
// what the connection uses.
func TestResolveProfile(t *testing.T) {
	if got := ResolveProfile(ProviderO365); got.ID != ProviderO365 {
		t.Errorf("ResolveProfile(o365) = %q", got.ID)
	}
	if got := ResolveProfile("some-new-provider"); got.ID != ProviderGeneric {
		t.Errorf("an unknown provider resolved to %q, want %q", got.ID, ProviderGeneric)
	}
	if got := ResolveProfile(""); got.ID != ProviderGeneric {
		t.Errorf("an empty provider resolved to %q, want %q", got.ID, ProviderGeneric)
	}
}

// TestProfilesIsACopy keeps the settings dialog from being able to rewrite the
// table every other request reads.
func TestProfilesIsACopy(t *testing.T) {
	first := Profiles()
	if len(first) == 0 {
		t.Fatal("no profiles are registered")
	}
	first[0].Label = "renamed by a caller"
	if again := Profiles(); again[0].Label == "renamed by a caller" {
		t.Error("Profiles handed out the table itself rather than a copy")
	}
}

// TestAcceptedAuthKinds is what keeps a self-hosted fork from being offered a
// consent button that cannot complete: an oauth kind only while the provider's
// endpoints are known and an application is configured.
func TestAcceptedAuthKinds(t *testing.T) {
	app := OAuthApplication{ClientID: "id", ClientSecret: "secret", RedirectURL: "https://interstorm.example/mail/callback"}

	o365 := ResolveProfile(ProviderO365)
	kinds := o365.AcceptedAuthKinds(app)
	if len(kinds) != 2 || kinds[0] != AuthKindOAuth || kinds[1] != AuthKindAppPassword {
		t.Errorf("o365 with an application accepted %v", kinds)
	}
	kinds = o365.AcceptedAuthKinds(OAuthApplication{})
	if len(kinds) != 1 || kinds[0] != AuthKindAppPassword {
		t.Errorf("o365 without an application accepted %v, want the app password only", kinds)
	}
	// A half-configured application is no application: a client id with no secret
	// produces a consent screen that comes back with an error nobody can read.
	kinds = o365.AcceptedAuthKinds(OAuthApplication{ClientID: "id"})
	if len(kinds) != 1 || kinds[0] != AuthKindAppPassword {
		t.Errorf("o365 with a half-configured application accepted %v", kinds)
	}

	// Yandex has no built-in endpoints, so its oauth kind is offered only once the
	// installation registered an application and filled the endpoints in.
	yandex := ResolveProfile(ProviderYandex360)
	if kinds := yandex.AcceptedAuthKinds(app); len(kinds) != 1 || kinds[0] != AuthKindAppPassword {
		t.Errorf("yandex 360 without endpoints accepted %v", kinds)
	}
	registered := OAuthApplication{
		ClientID: "id", ClientSecret: "secret",
		AuthorizeURL: "https://identity.example/authorize",
		TokenURL:     "https://identity.example/token",
	}
	if kinds := yandex.AcceptedAuthKinds(registered); len(kinds) != 2 || kinds[0] != AuthKindAppPassword {
		t.Errorf("yandex 360 with endpoints registered accepted %v", kinds)
	}

	// VK WorkSpace offers an app password only, so nothing about oauth can change
	// that.
	vk := ResolveProfile(ProviderVKWorkspace)
	if kinds := vk.AcceptedAuthKinds(app); len(kinds) != 1 || kinds[0] != AuthKindAppPassword {
		t.Errorf("vk workspace accepted %v", kinds)
	}
}

// TestEndpointsPreferTheInstallation checks that a fork which registered its own
// application gets its own endpoints rather than the profile's built-ins.
func TestEndpointsPreferTheInstallation(t *testing.T) {
	generic := ResolveProfile(ProviderGeneric)
	if !generic.Endpoints(OAuthApplication{}).Empty() {
		t.Error("the generic profile has built-in endpoints it should not have")
	}
	app := OAuthApplication{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthorizeURL: "https://identity.example/authorize",
		TokenURL:     "https://identity.example/token",
		Scopes:       "mail offline_access",
	}
	endpoints := generic.Endpoints(app)
	if endpoints.Empty() {
		t.Fatal("the installation's endpoints were not used")
	}
	if endpoints.TokenURL != "https://identity.example/token" {
		t.Errorf("token url = %q", endpoints.TokenURL)
	}
	if endpoints.Scopes != "mail offline_access" {
		t.Errorf("scopes = %q", endpoints.Scopes)
	}

	// The built-in scopes ask for offline_access, and without it there is no
	// refresh token and the mailbox stops working when the access token does.
	o365 := ResolveProfile(ProviderO365)
	if scopes := o365.Endpoints(OAuthApplication{}).Scopes; !strings.Contains(scopes, "offline_access") {
		t.Errorf("the o365 scopes do not ask for offline_access: %q", scopes)
	}
}

// TestTokenEndpointFor is the same condition AcceptedAuthKinds uses, so a mailbox is
// never handed a token endpoint that cannot complete.
func TestTokenEndpointFor(t *testing.T) {
	o365 := ResolveProfile(ProviderO365)
	if _, ok := TokenEndpointFor(o365, OAuthApplication{}, nil); ok {
		t.Error("a token endpoint was built with no application configured")
	}
	endpoint, ok := TokenEndpointFor(o365, OAuthApplication{ClientID: "id", ClientSecret: "secret"}, nil)
	if !ok {
		t.Fatal("no token endpoint was built for a configured application")
	}
	if endpoint.TokenURL != o365.OAuth.TokenURL {
		t.Errorf("token url = %q, want the profile's %q", endpoint.TokenURL, o365.OAuth.TokenURL)
	}
	if endpoint.ClientID != "id" || endpoint.ClientSecret != "secret" {
		t.Errorf("the application's credentials were not carried over")
	}
	if endpoint.Timeout <= 0 {
		t.Errorf("timeout = %s, want a bound", endpoint.Timeout)
	}
	if !endpoint.PrivateHosts.Empty() {
		t.Error("a private-host allowance appeared out of nowhere")
	}
}

// TestAuthorizeURL checks the consent screen a browser is sent to. state is what
// ties the callback back to the installation that asked for it, and dropping it is
// what makes a callback ambiguous between two mailboxes being connected at once.
func TestAuthorizeURL(t *testing.T) {
	o365 := ResolveProfile(ProviderO365)
	app := OAuthApplication{ClientID: "client-1", ClientSecret: "secret", RedirectURL: "https://interstorm.example/mail/callback"}
	raw, err := AuthorizeURL(o365, app, "state-7")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("the consent url is not a url: %v", err)
	}
	query := parsed.Query()
	for key, want := range map[string]string{
		"client_id":     "client-1",
		"response_type": "code",
		"redirect_uri":  "https://interstorm.example/mail/callback",
		"state":         "state-7",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if query.Get("scope") == "" {
		t.Error("no scope was asked for")
	}

	if _, err := AuthorizeURL(ResolveProfile(ProviderGeneric), app, "state-7"); err == nil {
		t.Error("a consent url was built for a profile with no endpoints")
	}
}

// TestNewFillsTheProfileDefaults is what the settings screen relies on: a mailbox is
// saved before anyone has a working credential, so the connection description has
// to be complete without contacting the provider.
func TestNewFillsTheProfileDefaults(t *testing.T) {
	client, err := New(Config{Provider: ProviderO365, Email: "support@interstorm.example"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if client.cfg.ImapHost != "outlook.office365.com" || client.cfg.ImapPort != DefaultImapPort {
		t.Errorf("imap = %s:%d", client.cfg.ImapHost, client.cfg.ImapPort)
	}
	if client.cfg.SmtpHost != "smtp.office365.com" || client.cfg.SmtpPort != DefaultSubmissionPort {
		t.Errorf("smtp = %s:%d", client.cfg.SmtpHost, client.cfg.SmtpPort)
	}
	if client.cfg.Timeout != 90*time.Second {
		t.Errorf("timeout = %s, want the profile's", client.cfg.Timeout)
	}
	if client.cfg.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("max body bytes = %d", client.cfg.MaxBodyBytes)
	}
	if len(client.cfg.Folders) != 1 || client.cfg.Folders[0] != InboxFolder {
		t.Errorf("folders = %v, want INBOX only", client.cfg.Folders)
	}

	// A row on a server inside the installation's own network keeps its hosts.
	client, err = New(Config{
		Provider: ProviderGeneric,
		Email:    "support@interstorm.example",
		ImapHost: "mail.internal", ImapPort: 1993,
		SmtpHost: "mail.internal", SmtpPort: 2587,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if client.cfg.ImapPort != 1993 || client.cfg.SmtpPort != 2587 {
		t.Errorf("the row's ports were overwritten: %d/%d", client.cfg.ImapPort, client.cfg.SmtpPort)
	}
}

// TestNewRefusesAHostlessProfile is the generic profile with nothing on the row:
// there is no server to talk to, and saying so at save time beats a connection
// error nobody can act on.
func TestNewRefusesAHostlessProfile(t *testing.T) {
	if _, err := New(Config{Provider: ProviderGeneric, Email: "support@interstorm.example"}); err == nil {
		t.Error("a client was built with no host on either side")
	}
}

// TestHelloName is the host a session introduces itself as. The mailbox's own domain
// is the answer when there is one, because it is a name a receiving server can
// check and one that matches the letters this mailbox sends.
func TestHelloName(t *testing.T) {
	if got := helloName("support@interstorm.example"); got != "interstorm.example" {
		t.Errorf("helloName = %q, want interstorm.example", got)
	}
	if got := helloName("support"); got != "interstorm.local" {
		t.Errorf("helloName without a domain = %q", got)
	}
}
