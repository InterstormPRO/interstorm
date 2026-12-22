package tasksvc_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	tasksvc "github.com/InterstormPRO/interstorm/services/api/internal/service/task"
)

// checkUpdateRefs only looks at the references an update changes. A row written
// before the rule may already hold a sprint or an assignee of another project,
// and saving anything else about it must keep working; restating the value it
// holds is not a change either. Naming a different foreign one stays refused,
// and a refused write must not touch the row. Upstream's test only covers
// naming a foreign reference on a clean task.
func TestUpdateTask_ExistingForeignSprintAndAssigneesDoNotBlockOtherUpdates(t *testing.T) {
	ctx := context.Background()
	repo := newFakeTaskRepo()
	projectA, projectB := uuid.New(), uuid.New()
	heldSprint, heldMember := uuid.New(), uuid.New()
	svc := tasksvc.New(repo).WithReferenceLookups(
		fakeSprints{heldSprint: projectB},
		fakeMembers{heldMember: projectB},
	)

	task, err := svc.CreateTask(ctx, taskdom.CreateTaskInput{ProjectID: projectA, Title: "Task"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	repo.mu.Lock()
	repo.tasks[task.ID].SprintID = &heldSprint
	repo.tasks[task.ID].AssigneeIDs = []uuid.UUID{heldMember}
	repo.mu.Unlock()

	if _, err := svc.UpdateTask(ctx, projectA, task.ID, taskdom.UpdateTaskInput{Title: "Renamed"}); err != nil {
		t.Fatalf("update of another field: unexpected error: %v", err)
	}

	sameSprint := &heldSprint
	sameMembers := []uuid.UUID{heldMember}
	updated, err := svc.UpdateTask(ctx, projectA, task.ID, taskdom.UpdateTaskInput{
		Title: "Renamed again", SprintID: &sameSprint, AssigneeIDs: &sameMembers,
	})
	if err != nil {
		t.Fatalf("update restating the held references: unexpected error: %v", err)
	}
	if updated.Title != "Renamed again" {
		t.Errorf("expected Title=Renamed again, got %q", updated.Title)
	}

	unknown := uuid.New()
	unknownSprint := &unknown
	if _, err := svc.UpdateTask(ctx, projectA, task.ID, taskdom.UpdateTaskInput{SprintID: &unknownSprint}); !errors.Is(err, taskdom.ErrTaskRefNotInProject) {
		t.Errorf("naming an unknown sprint: want ErrTaskRefNotInProject, got %v", err)
	}
	// One held assignee plus one never-held unknown one: only the new one is
	// looked up, and it is enough to refuse the write.
	added := []uuid.UUID{heldMember, unknown}
	if _, err := svc.UpdateTask(ctx, projectA, task.ID, taskdom.UpdateTaskInput{AssigneeIDs: &added}); !errors.Is(err, taskdom.ErrTaskRefNotInProject) {
		t.Errorf("adding a foreign assignee: want ErrTaskRefNotInProject, got %v", err)
	}

	got, err := svc.GetTask(ctx, projectA, task.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Title != "Renamed again" {
		t.Errorf("a refused update must not write: title %q", got.Title)
	}
	if got.SprintID == nil || *got.SprintID != heldSprint {
		t.Errorf("a refused update must not write: sprint %v, want the held %s", got.SprintID, heldSprint)
	}
	if len(got.AssigneeIDs) != 1 || got.AssigneeIDs[0] != heldMember {
		t.Errorf("a refused update must not write: assignees %v", got.AssigneeIDs)
	}
}
