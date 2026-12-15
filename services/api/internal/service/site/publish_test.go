package sitesvc

// Slice C — the publish pass: request-side guards, the ledger lifecycle and
// the HTTP ship. The SSH ship needs a live server and stays behind the same
// code path's error handling (unreachable target → failed ledger row).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// publishTarget puts an HTTP target into the fake repo.
func publishTarget(t *testing.T, repo *fakeSiteRepo, projectID uuid.UUID, url, secret string) *sitedom.SitePublishTarget {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{"method": "POST", "url": url})
	if err != nil {
		t.Fatal(err)
	}
	target := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: &projectID,
		Name:      "test target",
		Kind:      sitedom.TargetKindHTTP,
		Config:    cfg,
		Secret:    secret,
	}
	if err := repo.CreatePublishTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	return target
}

// waitForDeployStatus polls the fake ledger until the row reaches status —
// the publish pass runs on its own goroutine, exactly like production.
func waitForDeployStatus(t *testing.T, repo *fakeSiteRepo, deployID uuid.UUID, status string) sitedom.SiteDeploy {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d, ok := repo.deploySnapshot(deployID)
		if ok && d.Status == status {
			return d
		}
		time.Sleep(20 * time.Millisecond)
	}
	d, _ := repo.deploySnapshot(deployID)
	t.Fatalf("deploy never reached %q (stuck at %q)", status, d.Status)
	return sitedom.SiteDeploy{}
}

// buildSuccessResponse is the fake env's answer to the build script: a
// commit marker plus the base64 "archive".
func buildSuccessResponse(archive string) func(string) (string, int, error) {
	return func(string) (string, int, error) {
		return base64.StdEncoding.EncodeToString([]byte(archive)) + "\n", 0, nil
	}
}

func TestPublishRequiresTarget(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{}); !errors.Is(err, sitedom.ErrPublishTargetRequired) {
		t.Fatalf("Publish err = %v, want ErrPublishTargetRequired", err)
	}
}

func TestPublishRefusesNonReadySite(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	site.Status = sitedom.StatusCreating
	target := publishTarget(t, repo, site.ProjectID, "https://target.example/upload", "")
	_, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if !errors.Is(err, sitedom.ErrSiteNotReady) {
		t.Fatalf("Publish err = %v, want ErrSiteNotReady", err)
	}
}

func TestPublishRefusesUnknownTarget(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: uuid.New()})
	if !errors.Is(err, sitedom.ErrPublishTargetNotFound) {
		t.Fatalf("Publish err = %v, want ErrPublishTargetNotFound", err)
	}
}

func TestPublishHTTPSuccessShipsArchive(t *testing.T) {
	var gotAuth string
	var gotArchive string
	var gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("content type: %v", err)
			w.WriteHeader(400)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		part, err := mr.NextPart()
		if err != nil {
			t.Errorf("multipart: %v", err)
			w.WriteHeader(400)
			return
		}
		if part.FormName() != "dist" {
			t.Errorf("form field = %q, want dist", part.FormName())
		}
		body, _ := io.ReadAll(part)
		gotArchive = string(body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "abc1234\n", 0, nil },
			"npm run build": buildSuccessResponse("fake-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "tok123")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if deploy.Status != sitedom.DeployStatusPending {
		t.Fatalf("Publish returned deploy status %q, want pending", deploy.Status)
	}
	if deploy.CommitSHA != "abc1234" {
		t.Fatalf("deploy commit sha = %q, want abc1234", deploy.CommitSHA)
	}

	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}
	if gotMethod != "POST" || gotAuth != "Bearer tok123" {
		t.Fatalf("target saw method=%q auth=%q", gotMethod, gotAuth)
	}
	if gotArchive != "fake-tarball" {
		t.Fatalf("target saw archive %q", gotArchive)
	}
}

func TestPublishBuildFailureLandsFailed(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "", 0, nil },
			"npm run build": func(string) (string, int, error) {
				return "BUILD_FAILED\nerror TS2304: Cannot find name 'x'", 1, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	target := publishTarget(t, repo, site.ProjectID, "https://target.example/upload", "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusFailed)
	if final.ErrorMessage == nil || !strings.Contains(*final.ErrorMessage, "TS2304") {
		t.Fatalf("failed deploy error = %v, want the build log tail", final.ErrorMessage)
	}
}

func TestPublishHTTPTargetRefusalLandsFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("disk full"))
	}))
	defer srv.Close()

	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse("fake-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusFailed)
	if final.ErrorMessage == nil || !strings.Contains(*final.ErrorMessage, "500") {
		t.Fatalf("failed deploy error = %v, want the target's status", final.ErrorMessage)
	}
}

func TestPublishTargetValidation(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, nil)
	ctx := context.Background()

	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name:   "ok",
		Kind:   "ftp",
		Config: json.RawMessage(`{}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetKindInvalid) {
		t.Fatalf("unknown kind err = %v, want ErrPublishTargetKindInvalid", err)
	}
	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name:   "bad config",
		Kind:   sitedom.TargetKindSSH,
		Config: json.RawMessage(`{"host":"h","user":"u"}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetConfigInvalid) {
		t.Fatalf("incomplete ssh config err = %v, want ErrPublishTargetConfigInvalid", err)
	}
	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name:   "bad url",
		Kind:   sitedom.TargetKindHTTP,
		Config: json.RawMessage(`{"url":"ftp://example.com"}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetConfigInvalid) {
		t.Fatalf("non-http url err = %v, want ErrPublishTargetConfigInvalid", err)
	}
	// A valid ssh target registers; the secret comes back cleared.
	target, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name:   "prod server",
		Kind:   sitedom.TargetKindSSH,
		Config: json.RawMessage(`{"host":"example.com","user":"deploy","path":"/var/www"}`),
		Secret: "password",
	})
	if err != nil {
		t.Fatalf("CreatePublishTarget: %v", err)
	}
	if target.Secret != "" || !target.SecretSet {
		t.Fatalf("target secret = %q, secretSet = %v — want cleared + flagged", target.Secret, target.SecretSet)
	}
}
