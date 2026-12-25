package sitesvc

// The live preview's service half (slice J): EnsurePreview runs the config
// patch best-effort and the dev-server script for real.

import (
	"context"
	"errors"
	"strings"
	"testing"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

func TestEnsurePreviewBringsDevServerUp(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/preview-inject.mjs": func(string) (string, int, error) {
				return `{"patched":true}`, 0, nil
			},
			"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
				return `{"ready":true}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	if err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
	var inject, dev bool
	for _, script := range envs.execs {
		if strings.Contains(script, "node /tmp/paca-site-content/preview-inject.mjs") {
			inject = true
		}
		if strings.Contains(script, "node /tmp/paca-site-content/preview-dev.mjs") {
			dev = true
		}
	}
	if !inject || !dev {
		t.Fatalf("expected both preview scripts to run, got %v", envs.execs)
	}
}

func TestEnsurePreviewFailsWhenServerNotReady(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
				return `{"ready":false,"log":"ENOENT: astro not found"}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("expected ErrPreviewFailed, got %v", err)
	}
	if !strings.Contains(err.Error(), "astro not found") {
		t.Fatalf("expected the log tail in the error, got %v", err)
	}
}

// A workspace that has no dependencies is not a broken preview: the script
// starts installing them and the service says so, because the same npm keeps
// running and the next call will find the dev server startable.
func TestEnsurePreviewReportsInstalling(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
				return `{"ready":false,"installing":true,"log":"added 3 packages"}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrPreviewInstalling) {
		t.Fatalf("expected ErrPreviewInstalling, got %v", err)
	}
	if errors.Is(err, sitedom.ErrPreviewFailed) {
		t.Fatalf("installing must not read as a failure: %v", err)
	}
}

// The dev server has to run the project's own astro: an npx-fetched one boots
// outside the workspace and cannot resolve its imports, which is what left a
// freshly provisioned site with an empty preview frame.
func TestPreviewDevScriptInstallsAndUsesLocalAstro(t *testing.T) {
	for _, want := range []string{
		"'npm', 'install'",
		"node_modules', '.bin', 'astro",
		"installing: isRunning(INSTALL_PID)",
	} {
		if !strings.Contains(previewDevScript, want) {
			t.Errorf("preview-dev script lost %q", want)
		}
	}
	if strings.Contains(previewDevScript, "'npx', 'astro'") {
		t.Error("preview-dev must not start astro through npx")
	}
}

func TestEnsurePreviewInjectFailureIsBestEffort(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"node /tmp/paca-site-content/preview-inject.mjs": func(string) (string, int, error) {
				return "", 1, errors.New("exec blew up")
			},
			"node /tmp/paca-site-content/preview-dev.mjs": func(string) (string, int, error) {
				return `{"ready":true}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	// The config patch failing never fails the preview — the server still
	// comes up, only the click-to-edit runtime is missing.
	if err := svc.EnsurePreview(context.Background(), site.ProjectID, site.ID); err != nil {
		t.Fatalf("EnsurePreview: %v", err)
	}
}
