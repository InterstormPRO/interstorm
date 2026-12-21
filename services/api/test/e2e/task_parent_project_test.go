package e2e_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// sendTaskWrite sends a task create (POST, taskID empty) or update (PATCH)
// and returns the response for the caller to assert on and close.
func sendTaskWrite(t *testing.T, env *e2eEnv, client *http.Client, token, projID, taskID string, body map[string]any) *http.Response {
	t.Helper()
	method, target := http.MethodPost, fmt.Sprintf("%s/api/v1/projects/%s/tasks", env.base, projID)
	if taskID != "" {
		method, target = http.MethodPatch, target+"/"+taskID
	}
	req := mustRequest(env.ctx, t, method, target, jsonBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return mustDo(t, client, req)
}

// A task's parent must be a task of the same project: a member of one project
// must not be able to hang a task under a task of a project they cannot read.
func TestE2ETaskParent_MustBeInTheSameProject(t *testing.T) {
	t.Parallel()
	env := newE2EEnv(t)

	// The owner of the other project, and a task in it.
	seedTaskMemberUser(t, env, "parent-owner", "parentownerpass1")
	ownerClient, ownerToken := taskMemberLogin(t, env, "parent-owner", "parentownerpass1")
	otherProjID := createProjectForTasksViaAPI(t, env, ownerClient, ownerToken)
	foreignTask := idOf(createTaskViaAPIWithBody(t, env, ownerClient, ownerToken, otherProjID, map[string]any{"title": "Foreign task"}))

	// A user who is not a member of that project, with a project of their own.
	seedTaskMemberUser(t, env, "parent-outsider", "parentoutsiderpass1")
	client, token := taskMemberLogin(t, env, "parent-outsider", "parentoutsiderpass1")
	projID := createProjectForTasksViaAPI(t, env, client, token)
	local := idOf(createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{"title": "Local task"}))
	localParent := idOf(createTaskViaAPIWithBody(t, env, client, token, projID, map[string]any{"title": "Local parent"}))

	parentOf := func(t *testing.T, taskID string) any {
		t.Helper()
		req := mustRequest(env.ctx, t, http.MethodGet,
			fmt.Sprintf("%s/api/v1/projects/%s/tasks/%s", env.base, projID, taskID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp := mustDo(t, client, req)
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		var e envelope
		decodeJSON(t, resp, &e)
		return assertDataMap(t, e)["parent_task_id"]
	}

	t.Run("create_refuses_a_parent_from_another_project", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, "", map[string]any{"title": "Child", "parent_task_id": foreignTask})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
	})

	// Same answer as for a task of another project, so the error does not say
	// which ids exist elsewhere.
	t.Run("create_refuses_a_parent_that_does_not_exist", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, "", map[string]any{"title": "Child", "parent_task_id": uuid.NewString()})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
	})

	t.Run("update_refuses_a_parent_from_another_project", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, local, map[string]any{"parent_task_id": foreignTask})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusBadRequest)
		assertErrorCode(t, resp, "TASK_PARENT_NOT_IN_PROJECT")
		if got := parentOf(t, local); got != nil {
			t.Fatalf("expected the task to keep no parent, got %v", got)
		}
	})

	t.Run("a_parent_from_the_same_project_is_still_accepted", func(t *testing.T) {
		resp := sendTaskWrite(t, env, client, token, projID, local, map[string]any{"parent_task_id": localParent})
		defer func() { _ = resp.Body.Close() }()
		assertStatus(t, resp, http.StatusOK)
		if got := parentOf(t, local); got != localParent {
			t.Fatalf("expected parent %s, got %v", localParent, got)
		}
	})
}
