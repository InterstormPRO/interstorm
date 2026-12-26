package environmentsvc

// The gateway half of the port-forward cleanup (port-forward/TLS plan): the
// studio's HTTPS preview is a route keyed by one port forward, so removing the
// row — or the environment holding it — has to retire the route with it.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	caddyplatform "github.com/InterstormPRO/interstorm/services/api/internal/platform/caddy"
)

// fakePreviewGateway records the routes the environment deletes retire.
type fakePreviewGateway struct {
	removed []string
	err     error
}

func (f *fakePreviewGateway) RemovePreviewRoute(_ context.Context, key string) error {
	f.removed = append(f.removed, key)
	return f.err
}

// A removed forward is a hostname the internet still knows: leaving its route
// behind keeps the gateway dialing a port nothing publishes any more.
func TestDeletePortForward_RetiresPreviewRoute(t *testing.T) {
	envID := uuid.New()
	pfID := uuid.New()
	hostPort := 23001
	gw := &fakePreviewGateway{}
	repo := &mockRepo{
		findVisibleEnvironmentInProject: func(_ context.Context, _, _ uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID, Status: environmentdom.StatusRunning}, nil
		},
		findPortForwardByID: func(_ context.Context, id uuid.UUID) (*environmentdom.EnvironmentPortForward, error) {
			return &environmentdom.EnvironmentPortForward{ID: id, EnvironmentID: envID, HostPort: &hostPort}, nil
		},
	}
	svc := New(repo, "", "").WithPreviewProxy(gw)

	require.NoError(t, svc.DeletePortForward(context.Background(), uuid.New(), envID, pfID))
	assert.Equal(t, []string{caddyplatform.PreviewKey(pfID)}, gw.removed)
}

// A gateway that cannot be reached must never make a forward undeletable: the row
// is what the product reads, the route is cleanup.
func TestDeletePortForward_PreviewRouteFailureIsIgnored(t *testing.T) {
	envID := uuid.New()
	pfID := uuid.New()
	gw := &fakePreviewGateway{err: errors.New("admin unreachable")}
	repo := &mockRepo{
		findVisibleEnvironmentInProject: func(_ context.Context, _, _ uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID, Status: environmentdom.StatusRunning}, nil
		},
		findPortForwardByID: func(_ context.Context, id uuid.UUID) (*environmentdom.EnvironmentPortForward, error) {
			return &environmentdom.EnvironmentPortForward{ID: id, EnvironmentID: envID}, nil
		},
	}
	svc := New(repo, "", "").WithPreviewProxy(gw)

	require.NoError(t, svc.DeletePortForward(context.Background(), uuid.New(), envID, pfID))
	assert.Len(t, gw.removed, 1)
}

// Every forward of the environment loses its route, and the sweep runs while the
// rows can still be read — SoftDeleteEnvironment is what hides them.
func TestDeleteEnvironment_RetiresPreviewRoutes(t *testing.T) {
	envID := uuid.New()
	first, second := uuid.New(), uuid.New()
	var softDeleted bool
	gw := &fakePreviewGateway{}
	repo := &mockRepo{
		// No backend_ref: nothing for agent-runner to tear down, so the delete
		// needs no HTTP stub at all.
		findVisibleEnvironmentInProject: func(_ context.Context, _, _ uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID}, nil
		},
		listPortForwards: func(_ context.Context, got uuid.UUID) ([]*environmentdom.EnvironmentPortForward, error) {
			assert.Equal(t, envID, got)
			return []*environmentdom.EnvironmentPortForward{
				{ID: first, EnvironmentID: envID},
				{ID: second, EnvironmentID: envID},
			}, nil
		},
		softDeleteEnvironment: func(_ context.Context, id uuid.UUID) error {
			softDeleted = true
			assert.Equal(t, envID, id)
			return nil
		},
	}
	svc := New(repo, "", "").WithPreviewProxy(gw)

	require.NoError(t, svc.DeleteEnvironment(context.Background(), uuid.New(), envID))
	require.True(t, softDeleted)
	assert.ElementsMatch(t,
		[]string{caddyplatform.PreviewKey(first), caddyplatform.PreviewKey(second)}, gw.removed)
}

// With no gateway wired the deletes behave exactly as before: the setter is
// optional, like every other collaborator in this service.
func TestDeleteEnvironment_WithoutPreviewGateway(t *testing.T) {
	envID := uuid.New()
	var softDeleted bool
	repo := &mockRepo{
		findVisibleEnvironmentInProject: func(_ context.Context, _, _ uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID}, nil
		},
		softDeleteEnvironment: func(_ context.Context, _ uuid.UUID) error {
			softDeleted = true
			return nil
		},
	}
	svc := New(repo, "", "")

	require.NoError(t, svc.DeleteEnvironment(context.Background(), uuid.New(), envID))
	assert.True(t, softDeleted)
}

// A repository that refuses the list must not strand the delete either — the
// sweep is best effort from the first call to the last.
func TestDeleteEnvironment_PreviewSweepSurvivesAFailedList(t *testing.T) {
	envID := uuid.New()
	var softDeleted bool
	gw := &fakePreviewGateway{}
	repo := &mockRepo{
		findVisibleEnvironmentInProject: func(_ context.Context, _, _ uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID}, nil
		},
		listPortForwards: func(context.Context, uuid.UUID) ([]*environmentdom.EnvironmentPortForward, error) {
			return nil, errors.New("boom")
		},
		softDeleteEnvironment: func(_ context.Context, _ uuid.UUID) error {
			softDeleted = true
			return nil
		},
	}
	svc := New(repo, "", "").WithPreviewProxy(gw)

	require.NoError(t, svc.DeleteEnvironment(context.Background(), uuid.New(), envID))
	assert.True(t, softDeleted)
	assert.Empty(t, gw.removed)
}
