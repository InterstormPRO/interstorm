package sitesvc

// The publish half of the Site service (slice C of the Astro Sites plan):
// Publish builds the site inside its environment (astro build), pulls the
// dist/ archive back over the same exec surface the content pipeline uses
// and ships it — to a publish target (SSH: tar over an exec session, HTTP:
// multipart upload) or, for a 'interstorm'-hosted site, into the deployment's
// hosting volume the gateway Caddy serves from (slice F variant A) —
// recording every attempt in the deploy ledger
// (site_deploys). The build+ship runs off the request path: Publish returns
// as soon as the pending ledger row exists and the caller polls the ledger
// for the terminal status, the same posture as provisioning.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	gossh "golang.org/x/crypto/ssh"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// deployPassTimeout bounds one background build+ship pass. An Astro build
// plus an upload of a typical static site lands well under it; the budget
// only ever cuts off a runaway.
const deployPassTimeout = 10 * time.Minute

// maxDistArchiveBytes caps the dist archive a publish may carry (~60 MB of
// gzip — far beyond any Astro starter site). A bigger output means something
// went wrong in the build; refusing it beats streaming it over exec.
const maxDistArchiveBytes = 80 * 1024 * 1024

// killedBuildRetryPause is how long a pass waits before running a killed build
// again. The restart that kills it takes a few seconds to bring the container
// back, so the pause is that wait rather than a guess at a build duration.
const killedBuildRetryPause = 5 * time.Second

// interruptedExecWait bounds how long a retried build waits for the environment to
// answer an exec at all. The status row flips to running as soon as agent-runner
// reports a container, and an environment that is being recreated for a port forward
// still has its old container at that moment — so a retry aimed at the row alone
// lands on the corpse and buys the pass nothing.
const interruptedExecWait = 90 * time.Second

// decryptSecret unseals a target credential. Plaintext pass-through when no
// encryptor is configured — the mirror of encryptSecret.
func (s *Service) decryptSecret(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.encryptor == nil {
		return sealed, nil
	}
	return s.encryptor.Decrypt(sealed)
}

// Publish validates the request, writes the pending ledger row and starts
// the background build+ship pass. The HTTP surface stays fast: the deploy's
// lifecycle (pending → running → success/failed) lives in the ledger.
func (s *Service) Publish(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.PublishInput) (*sitedom.SiteDeploy, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.Status != sitedom.StatusReady {
		return nil, sitedom.ErrSiteNotReady
	}

	// The hosting mode decides the destination (slice F): a 'interstorm' site ships
	// to the deployment's hosting volume — no target, and the hosting must be
	// configured before the ledger row exists. An 'external' site needs one.
	var target *sitedom.SitePublishTarget
	if site.HostingMode == sitedom.HostingModeInterstorm {
		if !s.interstormHostingConfigured() {
			return nil, sitedom.ErrSiteHostingUnavailable
		}
	} else {
		if in.TargetID == uuid.Nil {
			return nil, sitedom.ErrPublishTargetRequired
		}
		target, err = s.repo.FindVisiblePublishTarget(ctx, projectID, in.TargetID)
		if err != nil {
			return nil, err
		}
	}

	// The commit SHA is best effort: a site without a Git workspace simply
	// publishes its working tree with an empty SHA.
	commitSHA := ""
	if s.contentEnv != nil && site.EnvironmentID != nil {
		dir := siteProjectDirRoot + "/" + site.Slug
		out, _, shaErr := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, *site.EnvironmentID,
			[]string{"bash", "-lc", "cd " + shellQuote(dir) + " && git rev-parse HEAD 2>/dev/null || true"})
		if shaErr == nil {
			commitSHA = strings.TrimSpace(out)
		}
	}

	var targetID *uuid.UUID
	if target != nil {
		targetID = &target.ID
	}
	deploy := &sitedom.SiteDeploy{
		ID:       uuid.New(),
		SiteID:   site.ID,
		TargetID: targetID,
		// Explicit status — the ledger's enum invariant, the same rule the
		// site row follows.
		Status:    sitedom.DeployStatusPending,
		CommitSHA: commitSHA,
		Trigger:   sitedom.DeployTriggerManual,
		CreatedBy: in.CreatedBy,
		CreatedAt: s.now(),
		UpdatedAt: s.now(),
	}
	if err := s.repo.CreateDeploy(ctx, deploy); err != nil {
		return nil, err
	}

	// The pass runs on its own context — an HTTP client hanging up must not
	// kill a build that is already halfway through.
	go func() {
		passCtx, cancel := context.WithTimeout(context.Background(), deployPassTimeout)
		defer cancel()
		s.runDeployPass(passCtx, site, target, deploy)
	}()
	return deploy, nil
}

// runDeployPass drives one ledger row to a terminal status: running, then
// success or failed with the failure message in the ledger.
func (s *Service) runDeployPass(ctx context.Context, site *sitedom.Site, target *sitedom.SitePublishTarget, deploy *sitedom.SiteDeploy) {
	s.finishDeployPass(ctx, site, deploy, s.executeDeploy(ctx, site, target, deploy))
}

// finishDeployPass lands one background pass's outcome on its ledger row —
// shared by the manual publish, the auto-deploy (slice G) and the rollback
// (slice G): every pass ends in success or failed, never in limbo. A
// success fans the site out (activity log + realtime) like any other site
// change.
func (s *Service) finishDeployPass(ctx context.Context, site *sitedom.Site, deploy *sitedom.SiteDeploy, err error) {
	if err != nil {
		errMsg := err.Error()
		if uerr := s.repo.UpdateDeployStatus(context.Background(), deploy.ID, sitedom.DeployStatusFailed, &errMsg); uerr != nil {
			err = errors.Join(err, uerr)
		}
		return
	}
	if err := s.repo.UpdateDeployStatus(context.Background(), deploy.ID, sitedom.DeployStatusSuccess, nil); err != nil {
		return
	}
	s.record(context.Background(), site, events.TopicSitePublished)
}

// executeDeploy is the build+ship body: wait for the environment, build,
// pull dist/ back, then ship it — to a publish target for an 'external'
// site, or into the deployment's hosting volume for a 'interstorm'-hosted one
// (target == nil, slice F variant A).
func (s *Service) executeDeploy(ctx context.Context, site *sitedom.Site, target *sitedom.SitePublishTarget, deploy *sitedom.SiteDeploy) error {
	if err := s.repo.UpdateDeployStatus(ctx, deploy.ID, sitedom.DeployStatusRunning, nil); err != nil {
		return err
	}
	if s.contentEnv == nil || site.EnvironmentID == nil {
		return fmt.Errorf("%w: the publish pipeline has no environment access", sitedom.ErrPublishFailed)
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrPublishFailed, err)
	}
	dir := siteProjectDirRoot + "/" + site.Slug

	archive, err := s.buildDistArchive(ctx, site, env, dir)
	if err != nil {
		return err
	}

	return s.shipArchive(ctx, site, target, archive)
}

// shipArchive ships one built archive to its destination — to a publish
// target for an 'external' site, or into the deployment's hosting volume for
// a 'interstorm'-hosted one (target == nil, slice F variant A). Shared by the
// manual publish, the auto-deploy and the rollback (slice G): every pass
// ends in the same ship step.
func (s *Service) shipArchive(ctx context.Context, site *sitedom.Site, target *sitedom.SitePublishTarget, archive []byte) error {
	if target == nil {
		// Interstorm hosting: the dist lands in the shared hosting volume and the
		// gateway's server entry hot-reloads around it.
		return s.publishToInterstormHosting(ctx, site, archive)
	}

	secret, err := s.decryptSecret(target.Secret)
	if err != nil {
		return fmt.Errorf("%w: unseal target credential: %v", sitedom.ErrPublishFailed, err)
	}
	switch target.Kind {
	case sitedom.TargetKindSSH:
		var cfg sshTargetConfig
		if err := json.Unmarshal(target.Config, &cfg); err != nil {
			return fmt.Errorf("%w: parse ssh target config: %v", sitedom.ErrPublishFailed, err)
		}
		if err := shipDistSSH(ctx, &cfg, secret, archive); err != nil {
			return err
		}
	case sitedom.TargetKindHTTP:
		var cfg httpTargetConfig
		if err := json.Unmarshal(target.Config, &cfg); err != nil {
			return fmt.Errorf("%w: parse http target config: %v", sitedom.ErrPublishFailed, err)
		}
		if err := shipDistHTTP(ctx, &cfg, secret, archive); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: unknown target kind %q", sitedom.ErrPublishFailed, target.Kind)
	}
	return nil
}

// killedBuildPause is the service's settle time before a killed build runs
// again: the const in production, shortened by the tests.
func (s *Service) killedBuildPause() time.Duration {
	if s.killedBuildDelay > 0 {
		return s.killedBuildDelay
	}
	return killedBuildRetryPause
}

// interruptedBuildError reports an exec that never reached the build because the
// environment's container had gone away underneath it — the other way the same
// restart kills a publish. The studio restarts an environment to apply a
// port-forward, and the exec in flight is answered with the daemon's
// "No such container" rather than with a build verdict. Only that signature is
// treated as a death: an exec refused for any other reason (bad credential,
// missing binary, a sandbox that is not coming back) is a real failure and stays
// one, because retrying it would only delay the truth.
func interruptedBuildError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"no such container", "container is not running", "no such exec"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// waitForEnvironmentExec probes the environment with a trivial exec until it
// answers, which is the only evidence that the container behind an environment id
// has actually been replaced. Best effort: a pass that runs out of patience builds
// anyway and lets the attempt report the truth.
func (s *Service) waitForEnvironmentExec(ctx context.Context, site *sitedom.Site, envID uuid.UUID, timeout, interval time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		_, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, envID, []string{"bash", "-lc", "echo paca-exec-probe"})
		if err == nil && exitCode == 0 {
			return
		}
		if !time.Now().Add(interval).Before(deadline) {
			s.log.Warn("site publish retry found the environment still unreachable", "site_id", site.ID, "slug", site.Slug, "err", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// buildDistArchive runs astro build in the site's workspace and pulls the
// dist/ archive back as a gzip tarball over exec stdout. Build output goes
// to a log file inside the environment so stdout stays a clean two-part
// stream: the commit marker line, then the base64 archive.
func (s *Service) buildDistArchive(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) ([]byte, error) {
	script := fmt.Sprintf(`set -e
cd %s
if ! npm run build >/tmp/astro-build.log 2>&1; then
  echo BUILD_FAILED
  tail -c 2000 /tmp/astro-build.log
  exit 1
fi
if [ ! -d dist ]; then
  echo BUILD_FAILED
  echo 'build produced no dist/ directory'
  exit 1
fi
tar -czf - dist | base64 -w0
echo`, shellQuote(dir))
	run := func() (string, int, error) {
		return s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	}
	out, exitCode, err := run()
	// A build that came back with nothing to say was killed, not rejected by the
	// code: either the exec died with the environment's container (an error that
	// says the container is gone) or the process was SIGKILLed before it could
	// tail its own log (a failed exit, silent). Both are the restart the studio
	// just caused, and the workspace on disk is untouched, so one more attempt
	// says something true instead of writing a failure the user did not cause.
	if err != nil && !interruptedBuildError(err) {
		return nil, fmt.Errorf("%w: build: %v", sitedom.ErrPublishFailed, err)
	}
	if err != nil || (exitCode != 0 && strings.TrimSpace(out) == "") {
		s.log.Warn("site publish build interrupted, retrying once", "site_id", site.ID, "slug", site.Slug, "exit", exitCode, "err", err)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: build: %v", sitedom.ErrPublishFailed, ctx.Err())
		case <-time.After(s.killedBuildPause()):
		}
		// The container is the one that just restarted: re-read it, then wait until it
		// answers an exec, so the retry is not fired into an environment that is still
		// being swapped underneath the same id.
		if refreshed, werr := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval); werr == nil {
			env = refreshed
		}
		s.waitForEnvironmentExec(ctx, site, env.ID, interruptedExecWait, s.killedBuildPause())
		out, exitCode, err = run()
		if err != nil {
			return nil, fmt.Errorf("%w: build: %v", sitedom.ErrPublishFailed, err)
		}
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: build failed (exit %d): %s", sitedom.ErrPublishFailed, exitCode, tailOutput(out))
	}
	trimmed := strings.TrimSpace(out)
	if strings.HasPrefix(trimmed, "BUILD_FAILED") {
		return nil, fmt.Errorf("%w: %s", sitedom.ErrPublishFailed, tailOutput(trimmed))
	}
	if len(trimmed) > maxDistArchiveBytes {
		return nil, fmt.Errorf("%w: dist archive is too large (%d bytes)", sitedom.ErrPublishFailed, len(trimmed))
	}
	archive, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed build output: %v", sitedom.ErrPublishFailed, err)
	}
	return archive, nil
}

// shipDistHTTP uploads the archive to an HTTP target as a multipart form —
// the field 'dist' carries the gzip tarball; the sealed secret, when
// present, travels as a bearer token. The target URL is operator-configured
// publish config (the same trust domain an SSH host is), so no allowlist
// applies — but redirects are refused: a target that answers 3xx would
// otherwise steer the upload somewhere the operator never configured.
func shipDistHTTP(ctx context.Context, cfg *httpTargetConfig, secret string, archive []byte) error {
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = "POST"
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("dist", "dist.tar.gz")
	if err != nil {
		return fmt.Errorf("%w: build upload: %v", sitedom.ErrPublishFailed, err)
	}
	if _, err := part.Write(archive); err != nil {
		return fmt.Errorf("%w: build upload: %v", sitedom.ErrPublishFailed, err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("%w: build upload: %v", sitedom.ErrPublishFailed, err)
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSpace(cfg.URL), &body)
	if err != nil {
		return fmt.Errorf("%w: build upload request: %v", sitedom.ErrPublishFailed, err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: http target unreachable: %v", sitedom.ErrPublishFailed, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		tail, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		return fmt.Errorf("%w: http target answered %d: %s", sitedom.ErrPublishFailed, resp.StatusCode, strings.TrimSpace(string(tail)))
	}
	return nil
}

// shipDistSSH places the archive on an SSH target: one exec session runs
// mkdir -p + tar -xzf - with the gzip tarball streamed through stdin. The
// sealed secret is a private key (PEM) or, when it isn't one, a password.
// Host keys are accepted as-is for MVP — the target's host:port is operator
// config, not attacker input (a known-hosts store is a later refinement).
func shipDistSSH(ctx context.Context, cfg *sshTargetConfig, secret string, archive []byte) error {
	addr := net.JoinHostPort(strings.TrimSpace(cfg.Host), fmt.Sprintf("%d", cfg.Port))
	authConfig := &gossh.ClientConfig{
		User:            strings.TrimSpace(cfg.User),
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec — see the doc comment
		Timeout:         30 * time.Second,
	}
	if signer, err := gossh.ParsePrivateKey([]byte(secret)); err == nil {
		authConfig.Auth = []gossh.AuthMethod{gossh.PublicKeys(signer)}
	} else if secret != "" {
		authConfig.Auth = []gossh.AuthMethod{gossh.Password(secret)}
	}

	client, err := gossh.Dial("tcp", addr, authConfig)
	if err != nil {
		return fmt.Errorf("%w: ssh target unreachable: %v", sitedom.ErrPublishFailed, err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("%w: ssh session: %v", sitedom.ErrPublishFailed, err)
	}
	defer session.Close()

	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("%w: ssh stdin: %v", sitedom.ErrPublishFailed, err)
	}
	var stderr bytes.Buffer
	session.Stderr = &stderr

	cmd := fmt.Sprintf("mkdir -p %s && tar -xzf - -C %s", shellQuote(cfg.Path), shellQuote(cfg.Path))
	if err := session.Start(cmd); err != nil {
		return fmt.Errorf("%w: ssh exec: %v", sitedom.ErrPublishFailed, err)
	}
	if _, err := stdin.Write(archive); err != nil {
		return fmt.Errorf("%w: ssh upload: %v", sitedom.ErrPublishFailed, err)
	}
	if err := stdin.Close(); err != nil {
		return fmt.Errorf("%w: ssh upload: %v", sitedom.ErrPublishFailed, err)
	}
	if err := session.Wait(); err != nil {
		return fmt.Errorf("%w: ssh extract failed: %v: %s", sitedom.ErrPublishFailed, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
