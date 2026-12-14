package worker

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// TestEvaluateLeaf_DocautoStatusReadsPublishedBlockVars covers the branch the
// document blocks exist to enable: a condition on the document's outcome reads
// the {{docauto.*}} values an earlier block published. The consumer is nil on
// purpose — nothing here may fall back to the task (Target included).
func TestEvaluateLeaf_DocautoStatusReadsPublishedBlockVars(t *testing.T) {
	w := &walker{blockVars: map[string]string{
		"docauto.status":      string(docautodom.DocumentFilled),
		"docauto.issue_count": "0",
	}}

	ok, err := w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldDocautoStatus, Operator: automationdom.OpEquals, Value: "filled",
		// A Target on a document-scoped leaf has no meaning and must not be
		// resolved against a task.
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetChildren},
	})
	if err != nil || !ok {
		t.Fatalf("expected docauto_status == filled to match, got %v, %v", ok, err)
	}

	ok, err = w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldDocautoIssueCount, Operator: automationdom.OpGreaterThan, Value: float64(0),
	})
	if err != nil || ok {
		t.Fatalf("expected zero issues not to be greater than zero, got %v, %v", ok, err)
	}
}

// TestEvaluateLeaf_DocautoStatusFallsBackToTheTaskDocument covers a graph whose
// document was produced outside this walk (filled by hand, or by an earlier
// automation): the condition still sees it, and the values it read are merged
// into the block vars so the nodes after it template the same document.
func TestEvaluateLeaf_DocautoStatusFallsBackToTheTaskDocument(t *testing.T) {
	stub := &docautoVarsStub{doc: &docautodom.Document{
		ID:     uuid.New(),
		Status: docautodom.DocumentFilled,
		Issues: []docautodom.Issue{{Field: "sum", Code: "regex", Message: "does not match the mask"}},
	}}
	c := &AutomationConsumer{docauto: stub}
	w := &walker{consumer: c, projectID: uuid.New(), task: &taskdom.Task{ID: uuid.New()}}

	ok, err := w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldDocautoIssueCount, Operator: automationdom.OpGreaterThan, Value: "0",
	})
	if err != nil || !ok {
		t.Fatalf("expected the task's document to be read when no block published one, got %v, %v", ok, err)
	}
	if w.blockVars["docauto.status"] != string(docautodom.DocumentFilled) {
		t.Fatalf("expected the resolved document to be published for the nodes after the condition, got %q", w.blockVars["docauto.status"])
	}
}

// TestWalk_DocautoConditionRoutesTheDocumentOutcome is the business case end to
// end: one branch for "the document is clean" and one for "it has problems",
// with the branch taken telling the two apart.
func TestWalk_DocautoConditionRoutesTheDocumentOutcome(t *testing.T) {
	updater := &fakeTaskUpdater{}
	stub := &docautoVarsStub{doc: &docautodom.Document{
		ID:     uuid.New(),
		Status: docautodom.DocumentFilled,
		Issues: []docautodom.Issue{{Field: "sum", Code: "regex", Message: "does not match the mask"}},
	}}
	c := &AutomationConsumer{repo: &fakeCronRepo{}, taskSvc: updater, docauto: stub, log: discardLogger()}

	condCfg, _ := json.Marshal(automationdom.ConditionConfig{Branches: []automationdom.ConditionBranch{
		{Handle: "ok", Tree: &automationdom.ConditionLeaf{Field: automationdom.FieldDocautoIssueCount, Operator: automationdom.OpEquals, Value: float64(0)}},
		{Handle: "problems", Tree: &automationdom.ConditionLeaf{Field: automationdom.FieldDocautoIssueCount, Operator: automationdom.OpGreaterThan, Value: float64(0)}},
	}})
	condition := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindCondition, Type: automationdom.ConditionNodeType, Config: condCfg}

	sentCfg, _ := json.Marshal(automationdom.ActionConfig{Update: &automationdom.TaskFieldUpdate{Tags: []string{"sent"}}})
	sent := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionUpdateTask), Config: sentCfg}
	checkCfg, _ := json.Marshal(automationdom.ActionConfig{Update: &automationdom.TaskFieldUpdate{Tags: []string{"needs-check"}}})
	check := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionUpdateTask), Config: checkCfg}

	okHandle, problemsHandle := "ok", "problems"
	w := &walker{
		consumer: c,
		task:     &taskdom.Task{ID: uuid.New()},
		runID:    uuid.New(),
		nodesByID: map[uuid.UUID]*automationdom.Node{
			condition.ID: condition,
			sent.ID:      sent,
			check.ID:     check,
		},
		outgoing: map[uuid.UUID][]*automationdom.Edge{condition.ID: {
			{ID: uuid.New(), SourceNodeID: condition.ID, SourceHandle: &okHandle, TargetNodeID: sent.ID},
			{ID: uuid.New(), SourceNodeID: condition.ID, SourceHandle: &problemsHandle, TargetNodeID: check.ID},
		}},
		visited: map[uuid.UUID]bool{},
	}
	w.walk(context.Background(), condition.ID)

	if updater.calls != 1 {
		t.Fatalf("expected exactly one branch to apply an action, got %d", updater.calls)
	}
	if updater.lastInput.Tags == nil || !slices.Equal(*updater.lastInput.Tags, []string{"needs-check"}) {
		t.Fatalf("a document with an issue must take the problem branch, got tags %v", updater.lastInput.Tags)
	}
}
