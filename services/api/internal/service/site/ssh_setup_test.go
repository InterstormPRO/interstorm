package sitesvc

// Tests for the SSH web-server wizard's service layer (growth-plan slice
// F, variant B): kind gate, domain normalization, credential hand-off and
// the platform client's error mapping.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	webserverplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/webserver"
)

// fakeSSHWebServer captures what the service handed the platform client.
type fakeSSHWebServer struct {
	result *webserverplatform.SetupResult
	err    error
	calls  int
	host   string
	port   int
	user   string
	secret string
	opts   webserverplatform.SetupOptions
}

func (f *fakeSSHWebServer) SetupVHost(_ context.Context, host string, port int, user, secret string, opts webserverplatform.SetupOptions) (*webserverplatform.SetupResult, error) {
	f.calls++
	f.host, f.port, f.user, f.secret, f.opts = host, port, user, secret, opts
	return f.result, f.err
}

// sshWebServerRepo returns a repo holding one ssh target ready for the
// wizard: host/port/user/path set, the secret in plaintext (no encryptor
// on these services — the documented fallback).
func sshWebServerRepo(projectID uuid.UUID) (*fakeSiteRepo, *sitedom.SitePublishTarget) {
	repo := newFakeSiteRepo()
	target := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: &projectID,
		Name:      "my server",
		Kind:      sitedom.TargetKindSSH,
		Config:    json.RawMessage(`{"host":"srv.example","port":2222,"user":"deploy","path":"/var/www/site"}`),
		Secret:    "pw",
	}
	repo.targets[target.ID] = target
	return repo, target
}

func TestSetupTargetWebServer_Success(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	fake := &fakeSSHWebServer{result: &webserverplatform.SetupResult{
		Kind: webserverplatform.KindNginx, Reloaded: true,
	}}
	svc := New(repo, nil).WithSSHWebServer(fake)

	out, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID,
		sitedom.SSHWebServerSetupInput{Domain: "  Example.COM  "})
	if err != nil {
		t.Fatal(err)
	}
	if out.TargetID != target.ID || out.Kind != "nginx" || out.Domain != "example.com" || out.Docroot != "/var/www/site" || !out.Reloaded {
		t.Fatalf("result = %+v", out)
	}
	if fake.calls != 1 || fake.host != "srv.example" || fake.port != 2222 || fake.user != "deploy" || fake.secret != "pw" {
		t.Fatalf("client received %+v", fake)
	}
	if fake.opts.Domain != "example.com" || fake.opts.Docroot != "/var/www/site" {
		t.Fatalf("client opts = %+v", fake.opts)
	}
}

func TestSetupTargetWebServer_RefusesNonSSH(t *testing.T) {
	projectID := uuid.New()
	repo, _ := sshWebServerRepo(projectID)
	target := &sitedom.SitePublishTarget{
		ID: uuid.New(), ProjectID: &projectID, Name: "hook",
		Kind: sitedom.TargetKindHTTP, Config: json.RawMessage(`{"method":"POST","url":"https://x.example"}`),
	}
	repo.targets[target.ID] = target
	fake := &fakeSSHWebServer{result: &webserverplatform.SetupResult{Kind: webserverplatform.KindCaddy, Reloaded: true}}
	svc := New(repo, nil).WithSSHWebServer(fake)

	_, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: "example.com"})
	if !errors.Is(err, sitedom.ErrPublishTargetKindInvalid) {
		t.Fatalf("http target = %v, want ErrPublishTargetKindInvalid", err)
	}
	if fake.calls != 0 {
		t.Fatal("the client must not run on a non-ssh target")
	}
}

func TestSetupTargetWebServer_InvalidDomain(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	svc := New(repo, nil).WithSSHWebServer(&fakeSSHWebServer{})

	for _, domain := range []string{"", "  ", "not a domain!", strings.Repeat("a", 254) + ".com"} {
		if _, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: domain}); !errors.Is(err, sitedom.ErrSiteDomainInvalid) {
			t.Fatalf("domain %q = %v, want ErrSiteDomainInvalid", domain, err)
		}
	}
}

func TestSetupTargetWebServer_Unavailable(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	svc := New(repo, nil)

	_, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: "example.com"})
	if !errors.Is(err, sitedom.ErrSSHWebServerUnavailable) {
		t.Fatalf("without a client = %v, want ErrSSHWebServerUnavailable", err)
	}
}

func TestSetupTargetWebServer_Undetected(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	svc := New(repo, nil).WithSSHWebServer(&fakeSSHWebServer{err: webserverplatform.ErrUndetected})

	_, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: "example.com"})
	if !errors.Is(err, sitedom.ErrSSHWebServerUndetected) {
		t.Fatalf("undetected = %v, want ErrSSHWebServerUndetected", err)
	}
}

func TestSetupTargetWebServer_SetupFailed(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	svc := New(repo, nil).WithSSHWebServer(&fakeSSHWebServer{err: errors.New("ssh exec failed: permission denied")})

	_, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: "example.com"})
	if !errors.Is(err, sitedom.ErrSSHWebServerSetupFailed) {
		t.Fatalf("setup failure = %v, want ErrSSHWebServerSetupFailed", err)
	}
}

func TestSetupTargetWebServer_BrokenTargetConfig(t *testing.T) {
	projectID := uuid.New()
	repo, target := sshWebServerRepo(projectID)
	target.Config = json.RawMessage(`{not json`)
	svc := New(repo, nil).WithSSHWebServer(&fakeSSHWebServer{result: &webserverplatform.SetupResult{Kind: webserverplatform.KindApache, Reloaded: true}})

	if _, err := svc.SetupTargetWebServer(context.Background(), projectID, target.ID, sitedom.SSHWebServerSetupInput{Domain: "example.com"}); !errors.Is(err, sitedom.ErrSSHWebServerSetupFailed) {
		t.Fatalf("broken config = %v, want ErrSSHWebServerSetupFailed", err)
	}
}

func TestSetupTargetWebServer_TargetNotFound(t *testing.T) {
	projectID := uuid.New()
	repo, _ := sshWebServerRepo(projectID)
	svc := New(repo, nil).WithSSHWebServer(&fakeSSHWebServer{})

	if _, err := svc.SetupTargetWebServer(context.Background(), projectID, uuid.New(), sitedom.SSHWebServerSetupInput{Domain: "example.com"}); !errors.Is(err, sitedom.ErrPublishTargetNotFound) {
		t.Fatalf("unknown target = %v, want ErrPublishTargetNotFound", err)
	}
}
