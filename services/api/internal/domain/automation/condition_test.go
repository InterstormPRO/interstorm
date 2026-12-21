package automationdom

import (
	"testing"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sprint"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

func leaf(field Field, op Operator, value any) *ConditionLeaf {
	return &ConditionLeaf{Field: field, Operator: op, Value: value}
}

func TestConditionLeaf_Evaluate_NilMatchesEverything(t *testing.T) {
	var l *ConditionLeaf
	if !l.Evaluate(&taskdom.Task{}, nil) {
		t.Fatal("expected nil condition leaf to evaluate true")
	}
}

func TestConditionLeaf_Evaluate_StatusEquals(t *testing.T) {
	statusID := uuid.New()
	task := &taskdom.Task{StatusID: &statusID}

	n := leaf(FieldStatus, OpEquals, statusID.String())
	if !n.Evaluate(task, nil) {
		t.Fatal("expected status_id equals match to be true")
	}

	other := uuid.New()
	n2 := leaf(FieldStatus, OpEquals, other.String())
	if n2.Evaluate(task, nil) {
		t.Fatal("expected status_id equals mismatch to be false")
	}
}

func TestConditionLeaf_Evaluate_StatusIsEmpty(t *testing.T) {
	task := &taskdom.Task{StatusID: nil}
	if !leaf(FieldStatus, OpIsEmpty, nil).Evaluate(task, nil) {
		t.Fatal("expected is_empty true for nil status")
	}
	if leaf(FieldStatus, OpIsNotEmpty, nil).Evaluate(task, nil) {
		t.Fatal("expected is_not_empty false for nil status")
	}
}

func TestConditionLeaf_Evaluate_PriorityComparisons(t *testing.T) {
	task := &taskdom.Task{Importance: 5}

	cases := []struct {
		op    Operator
		value float64
		want  bool
	}{
		{OpEquals, 5, true},
		{OpEquals, 3, false},
		{OpNotEquals, 3, true},
		{OpGreaterThan, 3, true},
		{OpGreaterThan, 5, false},
		{OpLessThan, 10, true},
		{OpLessThan, 5, false},
	}
	for _, c := range cases {
		got := leaf(FieldPriority, c.op, c.value).Evaluate(task, nil)
		if got != c.want {
			t.Errorf("importance=5 %s %v: got %v, want %v", c.op, c.value, got, c.want)
		}
	}
}

func TestConditionLeaf_Evaluate_TagsContains(t *testing.T) {
	task := &taskdom.Task{Tags: []string{"urgent", "bug"}}
	if !leaf(FieldTag, OpContains, "urgent").Evaluate(task, nil) {
		t.Fatal("expected contains match for present tag")
	}
	if leaf(FieldTag, OpContains, "feature").Evaluate(task, nil) {
		t.Fatal("expected contains mismatch for absent tag")
	}
	if leaf(FieldTag, OpIsEmpty, nil).Evaluate(task, nil) {
		t.Fatal("expected is_empty false when tags present")
	}
}

func TestConditionLeaf_Evaluate_AssigneeContains(t *testing.T) {
	memberID := uuid.New()
	task := &taskdom.Task{AssigneeIDs: []uuid.UUID{memberID}}
	if !leaf(FieldAssignee, OpContains, memberID.String()).Evaluate(task, nil) {
		t.Fatal("expected contains match for assigned member")
	}
	other := uuid.New()
	if leaf(FieldAssignee, OpContains, other.String()).Evaluate(task, nil) {
		t.Fatal("expected contains mismatch for unassigned member")
	}
}

func TestConditionLeaf_Evaluate_CustomField(t *testing.T) {
	task := &taskdom.Task{CustomFields: map[string]any{"release_tag": "v2"}}
	l := &ConditionLeaf{Field: FieldCustomField, FieldKey: "release_tag", Operator: OpEquals, Value: "v2"}
	if !l.Evaluate(task, nil) {
		t.Fatal("expected custom_field equals match")
	}
	missing := &ConditionLeaf{Field: FieldCustomField, FieldKey: "not_set", Operator: OpIsEmpty}
	if !missing.Evaluate(task, nil) {
		t.Fatal("expected is_empty true for a custom field key that isn't set")
	}
}

// A multi-select custom field with every option cleared is stored as [], which
// the task list filter already treats as unset.
func TestConditionLeaf_Evaluate_CustomFieldEmptyList(t *testing.T) {
	cleared := &taskdom.Task{CustomFields: map[string]any{"labels": []any{}}}
	set := &taskdom.Task{CustomFields: map[string]any{"labels": []any{"api"}}}
	isEmpty := &ConditionLeaf{Field: FieldCustomField, FieldKey: "labels", Operator: OpIsEmpty}
	isNotEmpty := &ConditionLeaf{Field: FieldCustomField, FieldKey: "labels", Operator: OpIsNotEmpty}
	if !isEmpty.Evaluate(cleared, nil) || isNotEmpty.Evaluate(cleared, nil) {
		t.Error("a cleared multi-select ([]) should be empty")
	}
	if isEmpty.Evaluate(set, nil) || !isNotEmpty.Evaluate(set, nil) {
		t.Error("a multi-select with a value should not be empty")
	}
}

// The condition editor stores a custom field's comparison value as the text
// of its input, so "5" must compare as the number 5, as compareInt does.
func TestConditionLeaf_Evaluate_CustomFieldNumberCompareTakesText(t *testing.T) {
	task := &taskdom.Task{CustomFields: map[string]any{"estimate": float64(10)}}
	cases := []struct {
		op    Operator
		value any
		want  bool
	}{
		{OpGreaterThan, "5", true},
		{OpGreaterThan, " 5 ", true},
		{OpGreaterThan, "50", false},
		{OpLessThan, "50", true},
		{OpLessThan, "5", false},
		{OpLessThan, "2.5e1", true},
		{OpGreaterThan, "abc", false},
		{OpLessThan, "abc", false},
		{OpGreaterThan, 5.0, true},
	}
	for _, c := range cases {
		l := &ConditionLeaf{Field: FieldCustomField, FieldKey: "estimate", Operator: c.op, Value: c.value}
		if got := l.Evaluate(task, nil); got != c.want {
			t.Errorf("estimate=10 %s %q: got %v, want %v", c.op, c.value, got, c.want)
		}
	}
}

// Dates travel over the wire as RFC 3339 strings everywhere else in this
// API (see compareTimePtr's doc comment) — the automation config panel's
// start_date/due_date pickers must send that shape, not a bare
// "YYYY-MM-DD" (what a plain <input type="date"> produces), or every
// comparison here silently evaluates false.
func TestConditionLeaf_Evaluate_DueDateComparisons(t *testing.T) {
	due := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	task := &taskdom.Task{DueDate: &due}

	cases := []struct {
		op    Operator
		value string
		want  bool
	}{
		{OpEquals, "2026-08-03T00:00:00Z", true},
		{OpEquals, "2026-08-04T00:00:00Z", false},
		{OpNotEquals, "2026-08-04T00:00:00Z", true},
		{OpGreaterThan, "2026-08-02T00:00:00Z", true},
		{OpGreaterThan, "2026-08-04T00:00:00Z", false},
		{OpLessThan, "2026-08-04T00:00:00Z", true},
		{OpLessThan, "2026-08-02T00:00:00Z", false},
	}
	for _, c := range cases {
		got := leaf(FieldDueDate, c.op, c.value).Evaluate(task, nil)
		if got != c.want {
			t.Errorf("due_date=2026-08-03 %s %v: got %v, want %v", c.op, c.value, got, c.want)
		}
	}
}

func TestConditionLeaf_Evaluate_DueDateIsEmpty(t *testing.T) {
	task := &taskdom.Task{DueDate: nil}
	if !leaf(FieldDueDate, OpIsEmpty, nil).Evaluate(task, nil) {
		t.Fatal("expected is_empty true for nil due_date")
	}
	if leaf(FieldDueDate, OpIsNotEmpty, nil).Evaluate(task, nil) {
		t.Fatal("expected is_not_empty false for nil due_date")
	}

	due := time.Now()
	set := &taskdom.Task{DueDate: &due}
	if leaf(FieldDueDate, OpIsEmpty, nil).Evaluate(set, nil) {
		t.Fatal("expected is_empty false when due_date is set")
	}
}

func TestConditionLeaf_Evaluate_StoryPointsIsEmpty(t *testing.T) {
	unset := &taskdom.Task{StoryPoints: nil}
	if !leaf(FieldStoryPoints, OpIsEmpty, nil).Evaluate(unset, nil) {
		t.Fatal("expected is_empty true for nil story_points")
	}
	if leaf(FieldStoryPoints, OpIsNotEmpty, nil).Evaluate(unset, nil) {
		t.Fatal("expected is_not_empty false for nil story_points")
	}
	if leaf(FieldStoryPoints, OpEquals, 3.0).Evaluate(unset, nil) {
		t.Fatal("expected equals false (and no panic) for nil story_points")
	}

	// Zero points is a value someone set, not an empty field.
	for _, points := range []int{0, 5} {
		set := &taskdom.Task{StoryPoints: &points}
		if !leaf(FieldStoryPoints, OpIsNotEmpty, nil).Evaluate(set, nil) {
			t.Fatalf("expected is_not_empty true when story_points=%d", points)
		}
		if leaf(FieldStoryPoints, OpIsEmpty, nil).Evaluate(set, nil) {
			t.Fatalf("expected is_empty false when story_points=%d", points)
		}
	}
}

// TestConditionLeaf_Evaluate_DateFieldRejectsNonRFC3339Value guards against
// the exact regression this once had: a bare "YYYY-MM-DD" value (what a
// native <input type="date"> produces) must not silently match — it isn't
// a valid RFC 3339 string, so time.Parse fails and the comparator falls
// back to its documented not-found-not-panic false, same as a mistyped
// numeric value would for compareInt.
func TestConditionLeaf_Evaluate_DateFieldRejectsNonRFC3339Value(t *testing.T) {
	due := time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	task := &taskdom.Task{DueDate: &due}
	if leaf(FieldDueDate, OpEquals, "2026-08-03").Evaluate(task, nil) {
		t.Fatal("expected a bare date-only value (not RFC 3339) to fail to match, not silently succeed")
	}
}

func TestConditionLeaf_Validate(t *testing.T) {
	if err := (&ConditionLeaf{}).Validate(); err == nil {
		t.Fatal("expected error for a leaf with no field")
	}
	badLeaf := &ConditionLeaf{Field: FieldCustomField, Operator: OpEquals}
	if err := badLeaf.Validate(); err == nil {
		t.Fatal("expected error for custom_field leaf missing field_key")
	}
	unknownOp := &ConditionLeaf{Field: FieldStatus, Operator: "bogus"}
	if err := unknownOp.Validate(); err == nil {
		t.Fatal("expected error for unknown operator")
	}
	if err := leaf(FieldStatus, OpEquals, "x").Validate(); err != nil {
		t.Fatalf("expected valid leaf to pass validation, got %v", err)
	}
}

func TestConditionLeaf_Validate_RejectsUnknownField(t *testing.T) {
	if err := leaf(Field("bogus"), OpEquals, "x").Validate(); err == nil {
		t.Fatal("expected error for unrecognized field")
	}
}

func TestConditionLeaf_Validate_RejectsOperatorNotImplementedForField(t *testing.T) {
	// compareStringSlice (tags/assignee_ids) has no OpEquals case — it would
	// silently and permanently evaluate false rather than erroring, so
	// Validate must reject the combination instead of letting it through.
	if err := leaf(FieldTag, OpEquals, "urgent").Validate(); err == nil {
		t.Fatal("expected error for tags + equals (not implemented by compareStringSlice)")
	}
	if err := leaf(FieldAssignee, OpEquals, "x").Validate(); err == nil {
		t.Fatal("expected error for assignee_ids + equals (not implemented by compareStringSlice)")
	}
	// compareInt (importance) has no is_empty/is_not_empty/contains case.
	if err := leaf(FieldPriority, OpIsEmpty, nil).Validate(); err == nil {
		t.Fatal("expected error for importance + is_empty (not implemented by compareInt)")
	}
	// Sanity check: the combinations each compare function DOES implement
	// still pass.
	if err := leaf(FieldTag, OpContains, "urgent").Validate(); err != nil {
		t.Fatalf("expected tags + contains to be valid, got %v", err)
	}
	if err := leaf(FieldPriority, OpGreaterThan, 1).Validate(); err != nil {
		t.Fatalf("expected importance + greater_than to be valid, got %v", err)
	}
}

func TestConditionLeaf_EvaluateAgainstTasks_EmptyIsAlwaysFalse(t *testing.T) {
	n := leaf(FieldTag, OpIsEmpty, nil)
	if n.EvaluateAgainstTasks(nil, "any") {
		t.Fatal("expected an empty task list to be false for match_mode any")
	}
	if n.EvaluateAgainstTasks(nil, "all") {
		t.Fatal("expected an empty task list to be false for match_mode all (no vacuous truth)")
	}
}

func TestConditionLeaf_EvaluateAgainstTasks_AnyRequiresOneMatch(t *testing.T) {
	statusID := uuid.New()
	other := uuid.New()
	n := leaf(FieldStatus, OpEquals, statusID.String())
	tasks := []*taskdom.Task{{StatusID: &other}, {StatusID: &statusID}, {StatusID: &other}}
	if !n.EvaluateAgainstTasks(tasks, "any") {
		t.Fatal("expected any-mode to match when at least one task satisfies the leaf")
	}
	if !n.EvaluateAgainstTasks(tasks, "") {
		t.Fatal("expected empty match_mode to default to any semantics")
	}
	noMatch := []*taskdom.Task{{StatusID: &other}, {StatusID: &other}}
	if n.EvaluateAgainstTasks(noMatch, "any") {
		t.Fatal("expected any-mode to be false when no task satisfies the leaf")
	}
}

func TestConditionLeaf_EvaluateAgainstTasks_AllRequiresEveryMatch(t *testing.T) {
	statusID := uuid.New()
	other := uuid.New()
	n := leaf(FieldStatus, OpEquals, statusID.String())
	allMatch := []*taskdom.Task{{StatusID: &statusID}, {StatusID: &statusID}}
	if !n.EvaluateAgainstTasks(allMatch, "all") {
		t.Fatal("expected all-mode to match when every task satisfies the leaf")
	}
	mixed := []*taskdom.Task{{StatusID: &statusID}, {StatusID: &other}}
	if n.EvaluateAgainstTasks(mixed, "all") {
		t.Fatal("expected all-mode to be false when any task fails to satisfy the leaf")
	}
}

// --- sprint-scoped fields -----------------------------------------------------

func TestConditionLeaf_Evaluate_SprintFields_NilSprintIsFalse(t *testing.T) {
	for _, f := range []Field{FieldSprintName, FieldSprintStatus, FieldSprintGoal, FieldSprintStartDate, FieldSprintEndDate} {
		if leaf(f, OpEquals, "x").Evaluate(&taskdom.Task{}, nil) {
			t.Fatalf("expected sprint field %q to evaluate false against a nil sprint, not panic or match", f)
		}
	}
}

func TestConditionLeaf_Evaluate_TaskFields_NilTaskIsFalse(t *testing.T) {
	if leaf(FieldStatus, OpIsEmpty, nil).Evaluate(nil, nil) {
		// is_empty on a nil task's nil status would otherwise be true —
		// confirm the nil-task guard short-circuits before the switch, not
		// just coincidentally matching.
		t.Fatal("expected a task field to evaluate false against a nil task, not fall through to a field-specific default")
	}
}

func TestConditionLeaf_Evaluate_SprintName(t *testing.T) {
	sprint := &sprintdom.Sprint{Name: "Sprint 4"}
	if !leaf(FieldSprintName, OpEquals, "Sprint 4").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_name equals match")
	}
	if !leaf(FieldSprintName, OpContains, "Sprint").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_name contains match")
	}
}

func TestConditionLeaf_Evaluate_SprintStatus(t *testing.T) {
	sprint := &sprintdom.Sprint{Status: sprintdom.SprintStatusActive}
	if !leaf(FieldSprintStatus, OpEquals, "active").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_status equals match")
	}
	if leaf(FieldSprintStatus, OpEquals, "completed").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_status equals mismatch to be false")
	}
}

func TestConditionLeaf_Evaluate_SprintGoal(t *testing.T) {
	if leaf(FieldSprintGoal, OpIsEmpty, nil).Evaluate(nil, &sprintdom.Sprint{}) != true {
		t.Fatal("expected sprint_goal is_empty true when Goal is nil")
	}
	goal := "Ship the automation epic"
	sprint := &sprintdom.Sprint{Goal: &goal}
	if !leaf(FieldSprintGoal, OpContains, "automation").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_goal contains match")
	}
	if leaf(FieldSprintGoal, OpIsEmpty, nil).Evaluate(nil, sprint) {
		t.Fatal("expected sprint_goal is_empty false once Goal is set")
	}
}

func TestConditionLeaf_Evaluate_SprintDates(t *testing.T) {
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	sprint := &sprintdom.Sprint{StartDate: &start, EndDate: &end}
	if !leaf(FieldSprintStartDate, OpEquals, "2026-08-01T00:00:00Z").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_start_date equals match")
	}
	if !leaf(FieldSprintEndDate, OpGreaterThan, "2026-08-01T00:00:00Z").Evaluate(nil, sprint) {
		t.Fatal("expected sprint_end_date greater_than match")
	}
	if !leaf(FieldSprintStartDate, OpIsEmpty, nil).Evaluate(nil, &sprintdom.Sprint{}) {
		t.Fatal("expected sprint_start_date is_empty true for an unset date")
	}
}

func TestConditionLeaf_Validate_SprintFields(t *testing.T) {
	if err := leaf(FieldSprintStatus, OpEquals, "active").Validate(); err != nil {
		t.Fatalf("expected valid sprint_status leaf to pass, got %v", err)
	}
	if err := leaf(FieldSprintStatus, OpContains, "active").Validate(); err == nil {
		t.Fatal("expected sprint_status + contains to be rejected (not implemented for that field)")
	}
	if err := leaf(FieldSprintName, OpContains, "x").Validate(); err != nil {
		t.Fatalf("expected valid sprint_name + contains leaf to pass, got %v", err)
	}
}

func TestIsSprintField(t *testing.T) {
	for _, f := range []Field{FieldSprintName, FieldSprintStatus, FieldSprintGoal, FieldSprintStartDate, FieldSprintEndDate} {
		if !IsSprintField(f) {
			t.Fatalf("expected %q to be a sprint field", f)
		}
	}
	for _, f := range []Field{FieldStatus, FieldSprint, FieldTitle} {
		if IsSprintField(f) {
			t.Fatalf("expected %q to NOT be a sprint field", f)
		}
	}
}

func TestParseTimeValue_RelativeAndAbsolute(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"now":                  now,
		"now+3d":               now.AddDate(0, 0, 3),
		"now-1d":               now.AddDate(0, 0, -1),
		"2026-01-02T00:00:00Z": time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	for in, want := range cases {
		got, err := ParseTimeValue(in, now)
		if err != nil || !got.Equal(want) {
			t.Fatalf("%q: got %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "now+xd", "tomorrow", "now+3"} {
		if _, err := ParseTimeValue(bad, now); err == nil {
			t.Fatalf("%q should not parse", bad)
		}
	}
}

func TestCompareDueDate_OverdueWithNow(t *testing.T) {
	past := time.Now().Add(-48 * time.Hour)
	leaf := &ConditionLeaf{Field: FieldDueDate, Operator: OpLessThan, Value: "now"}
	if !leaf.Evaluate(&taskdom.Task{DueDate: &past}, nil) {
		t.Fatal("a past due date is before now")
	}
	soon := time.Now().Add(24 * time.Hour)
	if leaf.Evaluate(&taskdom.Task{DueDate: &soon}, nil) {
		t.Fatal("a future due date is not before now")
	}
}

func TestCompareChildCountAndNumericStrings(t *testing.T) {
	if !CompareChildCount(3, OpGreaterThan, float64(2)) || CompareChildCount(1, OpGreaterThan, float64(2)) {
		t.Fatal("number comparison wrong")
	}
	if !CompareChildCount(0, OpEquals, "0") {
		t.Fatal("a numeric string value must work (the web form stores text)")
	}
	leaf := &ConditionLeaf{Field: FieldChildCount, Operator: OpEquals, Value: 0}
	if err := leaf.Validate(); err != nil {
		t.Fatalf("child_count equals should validate: %v", err)
	}
	if err := (&ConditionLeaf{Field: FieldChildCount, Operator: OpContains}).Validate(); err == nil {
		t.Fatal("contains is not valid for child_count")
	}
}

func TestConditionLeaf_EvaluateDocauto_Status(t *testing.T) {
	vars := map[string]string{"docauto.status": "filled"}
	if !leaf(FieldDocautoStatus, OpEquals, "filled").EvaluateDocauto(vars) {
		t.Fatal("expected docauto_status equals filled to match")
	}
	if leaf(FieldDocautoStatus, OpEquals, "failed").EvaluateDocauto(vars) {
		t.Fatal("expected docauto_status equals failed not to match")
	}
	if !leaf(FieldDocautoStatus, OpNotEquals, "disputed").EvaluateDocauto(vars) {
		t.Fatal("expected docauto_status not_equals disputed to match")
	}
}

func TestConditionLeaf_EvaluateDocauto_Counts(t *testing.T) {
	vars := map[string]string{"docauto.issue_count": "0", "docauto.disagreement_count": "3"}
	if leaf(FieldDocautoIssueCount, OpGreaterThan, float64(0)).EvaluateDocauto(vars) {
		t.Fatal("zero issues are not greater than zero")
	}
	if !leaf(FieldDocautoIssueCount, OpEquals, "0").EvaluateDocauto(vars) {
		t.Fatal("a numeric string value must work (the web form stores text)")
	}
	if !leaf(FieldDocautoDisagreementCount, OpGreaterThan, float64(2)).EvaluateDocauto(vars) {
		t.Fatal("three disagreements are greater than two")
	}
	if !leaf(FieldDocautoDisagreementCount, OpLessThan, float64(4)).EvaluateDocauto(vars) {
		t.Fatal("three disagreements are less than four")
	}
}

func TestConditionLeaf_EvaluateDocauto_NoDocumentOnlyMatchesIsEmpty(t *testing.T) {
	var noDoc map[string]string
	if leaf(FieldDocautoStatus, OpEquals, "filled").EvaluateDocauto(noDoc) {
		t.Fatal("a run with no document must not satisfy a status comparison")
	}
	if leaf(FieldDocautoIssueCount, OpEquals, float64(0)).EvaluateDocauto(noDoc) {
		t.Fatal("a run with no document must not satisfy an issue_count comparison")
	}
	if !leaf(FieldDocautoStatus, OpIsEmpty, nil).EvaluateDocauto(noDoc) {
		t.Fatal("is_empty is how a run with no document is expressed")
	}
	var nilLeaf *ConditionLeaf
	if !nilLeaf.EvaluateDocauto(noDoc) {
		t.Fatal("a nil leaf matches everything, like Evaluate")
	}
}

func TestConditionLeaf_Validate_DocautoFields(t *testing.T) {
	if err := leaf(FieldDocautoStatus, OpEquals, "filled").Validate(); err != nil {
		t.Fatalf("expected a valid docauto_status leaf to pass, got %v", err)
	}
	if err := leaf(FieldDocautoStatus, OpContains, "fill").Validate(); err == nil {
		t.Fatal("expected docauto_status + contains to be rejected (not implemented for that field)")
	}
	if err := leaf(FieldDocautoIssueCount, OpGreaterThan, float64(0)).Validate(); err != nil {
		t.Fatalf("expected a valid docauto_issue_count leaf to pass, got %v", err)
	}
	if err := leaf(FieldDocautoDisagreementCount, OpLessThan, float64(1)).Validate(); err != nil {
		t.Fatalf("expected a valid docauto_disagreement_count leaf to pass, got %v", err)
	}
}

func TestIsDocautoField(t *testing.T) {
	for _, f := range []Field{FieldDocautoStatus, FieldDocautoIssueCount, FieldDocautoDisagreementCount} {
		if !IsDocautoField(f) {
			t.Fatalf("expected %q to be a docauto field", f)
		}
	}
	for _, f := range []Field{FieldStatus, FieldSprintStatus, FieldChildCount, FieldCustomField} {
		if IsDocautoField(f) {
			t.Fatalf("expected %q to NOT be a docauto field", f)
		}
	}
}

func TestIsEventField(t *testing.T) {
	if !IsEventField(FieldEvent) {
		t.Fatal("expected event_field to be an event field")
	}
	// The task- and sprint-scoped groups must not answer to the event branch,
	// or a condition would read the wrong run context.
	for _, f := range []Field{FieldStatus, FieldCustomField, FieldSprintName, FieldDocautoStatus} {
		if IsEventField(f) {
			t.Fatalf("expected %q to NOT be an event field", f)
		}
	}
}

// eventLeaf builds an event-scoped leaf, which always needs a FieldKey naming
// the {{event.<key>}} variable to read.
func eventLeaf(key string, op Operator, value any) *ConditionLeaf {
	return &ConditionLeaf{Field: FieldEvent, FieldKey: key, Operator: op, Value: value}
}

func TestConditionLeaf_EvaluateEvent_TextOperators(t *testing.T) {
	vars := map[string]string{"order_id": "ORD-42", "status": "paid"}

	if !eventLeaf("order_id", OpEquals, "ORD-42").EvaluateEvent(vars) {
		t.Fatal("expected equals to match the supplied field")
	}
	if eventLeaf("order_id", OpEquals, "ORD-1").EvaluateEvent(vars) {
		t.Fatal("expected equals not to match a different order")
	}
	if !eventLeaf("order_id", OpNotEquals, "ORD-1").EvaluateEvent(vars) {
		t.Fatal("expected not_equals to match a different order")
	}
	if !eventLeaf("status", OpContains, "ai").EvaluateEvent(vars) {
		t.Fatal("expected contains to match inside the value")
	}
	if eventLeaf("status", OpContains, "ship").EvaluateEvent(vars) {
		t.Fatal("expected contains not to match a value that lacks the substring")
	}
	if !eventLeaf("status", OpIsNotEmpty, nil).EvaluateEvent(vars) {
		t.Fatal("expected is_not_empty for a field the caller sent")
	}
}

func TestConditionLeaf_EvaluateEvent_NumericOperators(t *testing.T) {
	// Event values always arrive as text — a declared "number" field included —
	// so the numeric operators have to parse rather than compare lexically.
	vars := map[string]string{"amount": "15000", "small": "9000", "shape": "not a number"}

	if !eventLeaf("amount", OpGreaterThan, float64(10000)).EvaluateEvent(vars) {
		t.Fatal("expected 15000 to be greater than 10000")
	}
	// "9000" sorts after "10000" as text; as a number it is smaller, which is
	// what an author writing "amount < 10000" means.
	if !eventLeaf("small", OpLessThan, float64(10000)).EvaluateEvent(vars) {
		t.Fatal("expected numeric comparison, not lexical")
	}
	if !eventLeaf("amount", OpEquals, "15000").EvaluateEvent(vars) {
		t.Fatal("expected an equals comparison against the web form's text value")
	}
	if eventLeaf("shape", OpGreaterThan, float64(1)).EvaluateEvent(vars) {
		t.Fatal("a non-numeric value must not satisfy a numeric operator")
	}
}

func TestConditionLeaf_EvaluateEvent_RawBodyKey(t *testing.T) {
	// {{event.raw}} is reachable by key, which is how one webhook routes
	// several message shapes without declaring every field of every one.
	vars := map[string]string{RawEventVarKey: `{"meta":{"channel":"email"}}`}
	if !eventLeaf(RawEventVarKey, OpContains, `"channel":"email"`).EvaluateEvent(vars) {
		t.Fatal("expected raw to expose the verbatim body")
	}
}

func TestConditionLeaf_EvaluateEvent_MissingFieldOnlyMatchesIsEmpty(t *testing.T) {
	vars := map[string]string{"order_id": "ORD-42", "blank": "  "}
	var noVars map[string]string

	if eventLeaf("customer", OpEquals, "").EvaluateEvent(noVars) {
		t.Fatal("a run activated without any event fields must not satisfy equals")
	}
	if eventLeaf("customer", OpIsNotEmpty, nil).EvaluateEvent(noVars) {
		t.Fatal("a missing field is not non-empty")
	}
	if !eventLeaf("customer", OpIsEmpty, nil).EvaluateEvent(noVars) {
		t.Fatal("is_empty is how a field nobody sent is expressed")
	}
	if !eventLeaf("blank", OpIsEmpty, nil).EvaluateEvent(vars) {
		t.Fatal("a field sent empty is the same as one not sent")
	}
	if eventLeaf("order_id", OpIsEmpty, nil).EvaluateEvent(vars) {
		t.Fatal("a field the caller sent is not empty")
	}
	var nilLeaf *ConditionLeaf
	if !nilLeaf.EvaluateEvent(vars) {
		t.Fatal("a nil leaf matches everything, like Evaluate")
	}
}

func TestConditionLeaf_Validate_EventField(t *testing.T) {
	for _, op := range []Operator{OpEquals, OpNotEquals, OpContains, OpGreaterThan, OpLessThan, OpIsEmpty, OpIsNotEmpty} {
		if err := eventLeaf("order_id", op, "ORD-42").Validate(); err != nil {
			t.Fatalf("expected event_field + %s to validate, got %v", op, err)
		}
	}
	if err := (&ConditionLeaf{Field: FieldEvent, Operator: OpEquals, Value: "x"}).Validate(); err == nil {
		t.Fatal("an event leaf with no field_key names no variable and must be rejected")
	}
	if err := eventLeaf("order_id", "starts_with", "ORD").Validate(); err == nil {
		t.Fatal("an unknown operator must be rejected")
	}
}
