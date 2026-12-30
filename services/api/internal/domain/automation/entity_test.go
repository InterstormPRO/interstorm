package automationdom

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestNodeRequiresTask(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		typ  string
		want bool
	}{
		{"built-in condition", KindCondition, ConditionNodeType, true},
		{"plugin condition", KindCondition, "com.acme.some_condition", true},
		{"call_api action does not require a task", KindAction, string(ActionCallAPI), false},
		{"trigger_ai_agent action does not require a task", KindAction, string(ActionTriggerAIAgent), false},
		{"update_task action requires a task", KindAction, string(ActionUpdateTask), true},
		{"plugin action conservatively requires a task", KindAction, "com.acme.some_action", true},
		{"trigger never requires a task itself", KindTrigger, string(TriggerCron), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NodeRequiresTask(tt.kind, tt.typ); got != tt.want {
				t.Errorf("NodeRequiresTask(%v, %q) = %v, want %v", tt.kind, tt.typ, got, tt.want)
			}
		})
	}
}

func TestNodeRunnableWithoutTask(t *testing.T) {
	condCfg := func(t *testing.T, branches ...ConditionBranch) json.RawMessage {
		t.Helper()
		b, err := json.Marshal(ConditionConfig{Branches: branches})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	actionCfg := func(t *testing.T, cfg ActionConfig) json.RawMessage {
		t.Helper()
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	condition := func(raw json.RawMessage) *Node {
		return &Node{Kind: KindCondition, Type: ConditionNodeType, Config: raw}
	}
	action := func(typ ActionType, raw json.RawMessage) *Node {
		return &Node{Kind: KindAction, Type: string(typ), Config: raw}
	}

	tests := []struct {
		name string
		node *Node
		want bool
	}{
		{
			"empty built-in condition still needs a task",
			condition(json.RawMessage(`{}`)),
			false,
		},
		{
			"condition on an event field is runnable without a task",
			condition(condCfg(t, ConditionBranch{Handle: "yes", Tree: &ConditionLeaf{Field: FieldEvent, FieldKey: "answer", Operator: OpEquals, Value: "yes"}})),
			true,
		},
		{
			"condition on a document field is runnable without a task",
			condition(condCfg(t, ConditionBranch{Handle: "ok", Tree: &ConditionLeaf{Field: FieldDocautoStatus, Operator: OpEquals, Value: "ready"}})),
			true,
		},
		{
			"condition mixing an event leaf with a task leaf needs a task",
			condition(condCfg(t,
				ConditionBranch{Handle: "event", Tree: &ConditionLeaf{Field: FieldEvent, FieldKey: "answer", Operator: OpEquals, Value: "yes"}},
				ConditionBranch{Handle: "task", Tree: &ConditionLeaf{Field: FieldStatus, Operator: OpEquals, Value: "done"}},
			)),
			false,
		},
		{
			"sprint-field condition needs a task (and a sprint)",
			condition(condCfg(t, ConditionBranch{Handle: "active", Tree: &ConditionLeaf{Field: FieldSprintStatus, Operator: OpEquals, Value: "active"}})),
			false,
		},
		{
			"jev condition needs a task",
			&Node{Kind: KindCondition, Type: JevConditionNodeType, Config: json.RawMessage(`{}`)},
			false,
		},
		{
			"plugin condition needs a task",
			&Node{Kind: KindCondition, Type: "com.acme.some_condition", Config: json.RawMessage(`{}`)},
			false,
		},
		{
			"create_task with no config is runnable without a task",
			action(ActionCreateTask, json.RawMessage(`{}`)),
			true,
		},
		{
			"create_task into another project with due_date now is runnable without a task",
			action(ActionCreateTask, actionCfg(t, ActionConfig{Create: &TaskCreate{
				Title:   "{{event.name}}",
				Dynamic: map[string]DynamicValue{"due_date": {Source: DynamicSourceNow, OffsetDays: intPtr(0)}},
			}})),
			true,
		},
		{
			"create_task that links to a parent needs a task",
			action(ActionCreateTask, actionCfg(t, ActionConfig{Create: &TaskCreate{Title: "lead", Link: "blocks"}})),
			false,
		},
		{
			"create_task copying from the task needs a task",
			action(ActionCreateTask, actionCfg(t, ActionConfig{Create: &TaskCreate{
				Title:   "lead",
				Dynamic: map[string]DynamicValue{"assignee_ids": {Source: DynamicSourceTask}},
			}})),
			false,
		},
		{
			"create_task copying from the parent needs a task",
			action(ActionCreateTask, actionCfg(t, ActionConfig{Create: &TaskCreate{
				Title:   "lead",
				Dynamic: map[string]DynamicValue{"tags": {Source: DynamicSourceParent}},
			}})),
			false,
		},
		{
			"create_task with a retarget needs a task",
			action(ActionCreateTask, actionCfg(t, ActionConfig{
				Create: &TaskCreate{Title: "lead"},
				Target: &TaskTarget{Kind: TaskTargetChildren},
			})),
			false,
		},
		{
			"notify by member ids is runnable without a task",
			action(ActionNotify, actionCfg(t, ActionConfig{Notify: &NotifyAction{MemberIDs: []uuid.UUID{uuid.New()}, Message: "lead arrived"}})),
			true,
		},
		{
			"notify by role recipients needs a task",
			action(ActionNotify, actionCfg(t, ActionConfig{Notify: &NotifyAction{Recipients: []string{RecipientAssignees}, Message: "lead arrived"}})),
			false,
		},
		{
			"notify with a retarget needs a task",
			action(ActionNotify, actionCfg(t, ActionConfig{
				Notify: &NotifyAction{MemberIDs: []uuid.UUID{uuid.New()}, Message: "lead arrived"},
				Target: &TaskTarget{Kind: TaskTargetParent},
			})),
			false,
		},
		{
			"mail_send is runnable without a task",
			action(ActionSendMail, json.RawMessage(`{}`)),
			true,
		},
		{
			"update_task needs a task",
			action(ActionUpdateTask, json.RawMessage(`{}`)),
			false,
		},
		{
			"docauto blocks need a task",
			action(ActionDocautoParseScan, json.RawMessage(`{}`)),
			false,
		},
		{
			"trigger node is not task-requiring",
			&Node{Kind: KindTrigger, Type: string(TriggerAPITrigger)},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NodeRunnableWithoutTask(tt.node); got != tt.want {
				t.Errorf("NodeRunnableWithoutTask() = %v, want %v", got, tt.want)
			}
		})
	}
}

func intPtr(v int) *int { return &v }
