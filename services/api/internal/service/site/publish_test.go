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

// TestPublishKilledBuildRetriesOnce covers the death the studio itself causes:
// opening the preview asks the environment for a port-forward, the environment
// applies one by restarting, and the build already running inside it is killed.
// A real build failure always carries the script's own log tail, so a failed
// exit with no output is that death — not a verdict about the site — and the
// pass runs the same build once more instead of writing a failure the user never
// caused.
func TestPublishKilledBuildRetriesOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	// The channel is the call counter: the pass runs on its own goroutine and
	// a plain int would be a data race the tests are not allowed to have.
	calls := make(chan struct{}, 8)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "abc1234\n", 0, nil },
			"npm run build": func(string) (string, int, error) {
				calls <- struct{}{}
				if len(calls) == 1 {
					// exit 137 = SIGKILL, and no output at all.
					return "", 137, nil
				}
				return base64.StdEncoding.EncodeToString([]byte("fake-tarball")) + "\n", 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	svc.killedBuildDelay = time.Millisecond
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}
	if n := len(calls); n != 2 {
		t.Fatalf("build ran %d times, want the killed attempt plus the retry", n)
	}
}

// TestPublishLostContainerBuildRetriesOnce covers the same restart from the other
// side: when the environment's container is gone before the exec is even created,
// agent-runner answers with the daemon's "No such container" instead of a failed
// exit. Nothing about the site is wrong — the publish simply ran into a restart —
// so the pass waits for the environment to come back and builds once more.
func TestPublishLostContainerBuildRetriesOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	calls := make(chan struct{}, 8)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "abc1234\n", 0, nil },
			"npm run build": func(string) (string, int, error) {
				calls <- struct{}{}
				if len(calls) == 1 {
					return "", 0, errors.New(`agent-runner: exec in environment: agent-runner returned 500: {"error":"exec failed: sandbox/docker: exec create: Error response from daemon: No such container: 4921c34cf4ae"}`)
				}
				return base64.StdEncoding.EncodeToString([]byte("fake-tarball")) + "\n", 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	svc.killedBuildDelay = time.Millisecond
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}
	if n := len(calls); n != 2 {
		t.Fatalf("build ran %d times, want the lost attempt plus the retry", n)
	}
}

// TestPublishRetryWaitsForTheEnvironmentToAnswer covers what the retry is actually
// waiting for. An environment row reads running as soon as agent-runner reports a
// container, and while Docker is still swapping that container the id answers nothing
// — so a retry aimed at the row lands on the corpse and the pass fails for the second
// time in the same second. The pass now probes with a trivial exec and only builds
// once the environment answers.
func TestPublishRetryWaitsForTheEnvironmentToAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	builds := make(chan struct{}, 8)
	probes := make(chan struct{}, 32)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "abc1234\n", 0, nil },
			"npm run build": func(string) (string, int, error) {
				builds <- struct{}{}
				if len(builds) == 1 {
					return "", 0, errors.New(`agent-runner: exec in environment: agent-runner returned 500: {"error":"exec failed: sandbox/docker: exec create: Error response from daemon: No such container: f09d4a67"}`)
				}
				return base64.StdEncoding.EncodeToString([]byte("fake-tarball")) + "\n", 0, nil
			},
			// The reachability probe: the replacement container takes two polls.
			"paca-exec-probe": func(string) (string, int, error) {
				probes <- struct{}{}
				if len(probes) <= 2 {
					return "", 0, errors.New("agent-runner: exec in environment: No such container: f09d4a67")
				}
				return "", 0, nil
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	svc.killedBuildDelay = time.Millisecond
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}
	if n := len(builds); n != 2 {
		t.Fatalf("build ran %d times, want the lost attempt plus one after the environment answered", n)
	}
	if n := len(probes); n < 3 {
		t.Fatalf("the retry probed %d times, want it to wait for the environment to answer", n)
	}
}

// TestPublishExecFailureIsNotRetried keeps the retry narrow: an exec refused for a
// reason that is not a vanished container will not fix itself by being asked
// again, and the owner is owed the real error rather than a second delay.
func TestPublishExecFailureIsNotRetried(t *testing.T) {
	calls := make(chan struct{}, 8)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git rev-parse": func(string) (string, int, error) { return "abc1234\n", 0, nil },
			"npm run build": func(string) (string, int, error) {
				calls <- struct{}{}
				return "", 0, errors.New("agent-runner: exec in environment: permission denied")
			},
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	svc.killedBuildDelay = time.Millisecond
	target := publishTarget(t, repo, site.ProjectID, "https://target.example/upload", "")

	deploy, err := svc.Publish(context.Background(), site.ProjectID, site.ID, sitedom.PublishInput{TargetID: target.ID})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusFailed)
	if final.ErrorMessage == nil || !strings.Contains(*final.ErrorMessage, "permission denied") {
		t.Fatalf("failed deploy error = %v, want the exec's own refusal", final.ErrorMessage)
	}
	if n := len(calls); n != 1 {
		t.Fatalf("build ran %d times, want no retry for an error that is not a restart", n)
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
