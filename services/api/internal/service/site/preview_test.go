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
