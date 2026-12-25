package dto

// The studio's ledger and its version-history sheet label every row with what
// asked for the build, and publish-status nests two of these rows. A field that
// exists on the entity but is missing from the response view is invisible to the
// compiler and silently renders an empty label — which is exactly what happened
// to `trigger` after migration 000153. These tests pin the JSON contract the web
// app reads, so a future field can be dropped only loudly.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// deployFixture builds one successful 'auto' ledger row with every optional
// column present, so the mapping has nothing to silently skip.
func deployFixture(siteID, id, targetID, rollbackOf uuid.UUID, at time.Time) sitedom.SiteDeploy {
	msg := "astro build exited 1"
	return sitedom.SiteDeploy{
		ID:           id,
		SiteID:       siteID,
		TargetID:     &targetID,
		CommitSHA:    "abc1234",
		RollbackOf:   &rollbackOf,
		Trigger:      sitedom.DeployTriggerAuto,
		Status:       sitedom.DeployStatusSuccess,
		ErrorMessage: &msg,
		CreatedBy:    &siteID,
		CreatedAt:    at,
		UpdatedAt:    at,
	}
}

// TestDeployResponseCarriesTheLedgerContract: every column the studio renders has
// to reach the client under the name it renders it by.
func TestDeployResponseCarriesTheLedgerContract(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	siteID := uuid.New()
	deployID := uuid.New()
	targetID := uuid.New()
	rollbackOf := uuid.New()

	row := deployFixture(siteID, deployID, targetID, rollbackOf, now)
	resp := DeployFromEntity(&row)

	if resp.ID != deployID {
		t.Errorf("id = %v, want %v", resp.ID, deployID)
	}
	if resp.SiteID != siteID {
		t.Errorf("site_id = %v, want %v", resp.SiteID, siteID)
	}
	if resp.TargetID == nil || *resp.TargetID != targetID {
		t.Errorf("target_id = %v, want %v", resp.TargetID, targetID)
	}
	if resp.RollbackOf == nil || *resp.RollbackOf != rollbackOf {
		t.Errorf("rollback_of = %v, want %v", resp.RollbackOf, rollbackOf)
	}
	if resp.CommitSHA != "abc1234" {
		t.Errorf("commit_sha = %q, want abc1234", resp.CommitSHA)
	}
	if resp.Trigger != sitedom.DeployTriggerAuto {
		t.Errorf("trigger = %q, want %q", resp.Trigger, sitedom.DeployTriggerAuto)
	}
	if resp.Status != sitedom.DeployStatusSuccess {
		t.Errorf("status = %q, want %q", resp.Status, sitedom.DeployStatusSuccess)
	}
	if resp.ErrorMessage == nil || *resp.ErrorMessage == "" {
		t.Error("error_message dropped, and the panel would lose the failure text")
	}

	// The wire name matters as much as the value: the frontend reads snake_case.
	wire := marshalWire(t, resp)
	for _, key := range []string{
		"id", "site_id", "target_id", "commit_sha", "trigger",
		"status", "error_message", "rollback_of", "created_at", "updated_at",
	} {
		if _, ok := wire[key]; !ok {
			t.Errorf("deploy JSON lost %q", key)
		}
	}
}

// TestPublishStatusResponseKeepsNestedDeploys: the studio header polls this one
// read instead of joining three endpoints, so both nested ledger rows have to
// arrive with the same fields as a bare deploy.
func TestPublishStatusResponseKeepsNestedDeploys(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	siteID := uuid.New()
	active := deployFixture(siteID, uuid.New(), uuid.New(), uuid.Nil, now)
	last := deployFixture(siteID, uuid.New(), uuid.New(), uuid.Nil, now.Add(time.Minute))

	resp := PublishStatusFromEntity(&sitedom.PublishStatus{
		HostingMode:     sitedom.HostingModeInterstorm,
		PublicURL:       "https://landing.example.test",
		PlatformHost:    "landing.example.test",
		CustomDomain:    "www.example.test",
		HasDist:         true,
		Published:       true,
		HeadSHA:         "abc1234",
		HeadCommittedAt: &now,
		PublishedSHA:    "abc1234",
		ActiveDeploy:    &active,
		LastDeploy:      &last,
	})
	if resp.ActiveDeploy == nil || resp.LastDeploy == nil {
		t.Fatalf("nested deploys lost: active=%v last=%v", resp.ActiveDeploy, resp.LastDeploy)
	}
	if resp.ActiveDeploy.Trigger != sitedom.DeployTriggerAuto {
		t.Errorf("active_deploy.trigger = %q, want auto", resp.ActiveDeploy.Trigger)
	}
	if resp.LastDeploy.Trigger != sitedom.DeployTriggerAuto {
		t.Errorf("last_deploy.trigger = %q, want auto", resp.LastDeploy.Trigger)
	}
	// dirty=false and needs_publish=false are real answers, so they must travel
	// as booleans rather than being omitted when zero.
	if resp.Dirty {
		t.Error("dirty must default to false, not vanish")
	}

	wire := marshalWire(t, resp)
	for _, key := range []string{
		"hosting_mode", "public_url", "platform_host", "custom_domain", "has_dist",
		"published", "head_sha", "head_committed_at", "dirty", "published_sha",
		"needs_publish", "active_deploy", "last_deploy",
	} {
		if _, ok := wire[key]; !ok {
			t.Errorf("publish-status JSON lost %q", key)
		}
	}
	nested, ok := wire["last_deploy"].(map[string]any)
	if !ok {
		t.Fatalf("last_deploy is not an object: %T", wire["last_deploy"])
	}
	if nested["trigger"] != sitedom.DeployTriggerAuto {
		t.Errorf("last_deploy.trigger = %v, want auto", nested["trigger"])
	}
}

// marshalWire encodes and decodes back into a generic map, which is what proves a
// json tag exists rather than that a Go field does.
func marshalWire(t *testing.T, v any) map[string]any {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return wire
}
