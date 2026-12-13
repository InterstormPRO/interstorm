package automationdom

// The mail trigger's domain-level contracts. These are the two places a mistake costs
// silently: a node type the builder lists but the engine refuses, or a wire string that
// stops matching the one the mail service writes. Neither fails a build; both leave a
// project with an automation that never runs.

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// TestMailTriggerTypeNameIsTheWireContract: mailsvc writes this exact string into
// interstorm.mail_activities' event_type without importing this package, and the consumer
// matches it against a node's type. The value is the contract, so it is pinned here as
// well as in the service's own guard.
func TestMailTriggerTypeNameIsTheWireContract(t *testing.T) {
	if TriggerMailNewMessage != TriggerType("mail_new_message") {
		t.Fatalf("TriggerMailNewMessage = %q, the mail service announces %q",
			TriggerMailNewMessage, "mail_new_message")
	}
	if !ValidBuiltinTriggerTypes[TriggerMailNewMessage] {
		t.Error("mail_new_message is not accepted as a trigger node type, so it cannot be saved")
	}
}

// TestBuiltinBlocksCoverEveryTriggerType is the registry's completeness invariant in both
// directions. A type valid but not listed is a node the builder will not offer and the
// superadmin cannot toggle; a type listed but not valid is a palette entry the API refuses
// to save.
func TestBuiltinBlocksCoverEveryTriggerType(t *testing.T) {
	listed := map[string]bool{}
	for _, block := range BuiltinBlocks() {
		if block.Kind != KindTrigger {
			continue
		}
		if listed[block.Type] {
			t.Errorf("trigger block %q is listed twice", block.Type)
		}
		listed[block.Type] = true
		if !ValidBuiltinTriggerTypes[TriggerType(block.Type)] {
			t.Errorf("the catalog lists trigger %q, which the domain rejects", block.Type)
		}
	}
	for triggerType := range ValidBuiltinTriggerTypes {
		if !listed[string(triggerType)] {
			t.Errorf("trigger %q is valid but missing from BuiltinBlocks", triggerType)
		}
	}
}

// TestTriggerConfigMailboxIDIsOptional is the narrowing field's shape: empty means every
// mailbox of the project, and a config written before the field existed must still parse,
// because graphs already stored in automation_nodes were saved without it.
func TestTriggerConfigMailboxIDIsOptional(t *testing.T) {
	mailboxID := uuid.New()
	encoded, err := json.Marshal(TriggerConfig{MailboxID: &mailboxID})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var narrowed TriggerConfig
	if err := json.Unmarshal(encoded, &narrowed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if narrowed.MailboxID == nil || *narrowed.MailboxID != mailboxID {
		t.Fatalf("MailboxID = %v, want it to survive the node's JSONB round trip", narrowed.MailboxID)
	}

	var before TriggerConfig
	if err := json.Unmarshal([]byte(`{"status_id":"`+uuid.New().String()+`"}`), &before); err != nil {
		t.Fatalf("a config written without mailbox_id no longer parses: %v", err)
	}
	if before.MailboxID != nil {
		t.Errorf("MailboxID = %v, want an unset narrowing to stay unset", before.MailboxID)
	}
	// The empty config is what every mail trigger gets until someone picks a mailbox.
	var empty TriggerConfig
	if err := json.Unmarshal([]byte(`{}`), &empty); err != nil || empty.MailboxID != nil {
		t.Errorf("empty config = %+v, %v, want no narrowing", empty, err)
	}
	if _, err := json.Marshal(TriggerConfig{}); err != nil {
		t.Errorf("marshalling an unset narrowing failed: %v", err)
	}
}

// TestWalkContextCarriesTheRequestAcrossTheJSONBBoundary. A paused walk's whole world is
// one JSON blob, so a mail field that does not round-trip is a resumed graph templating
// an empty subject into a customer's reply — and an old row, written before mail existed,
// that refuses to parse is a run stuck pending forever.
func TestWalkContextCarriesTheRequestAcrossTheJSONBBoundary(t *testing.T) {
	threadID, taskID := uuid.New(), uuid.New()
	encoded, err := json.Marshal(WalkContext{
		MailThreadID: &threadID,
		MailVars:     map[string]string{"mail.subject": "Не приходит счёт", "mail.message_id": uuid.New().String()},
		BlockVars:    map[string]string{"docauto.document_id": uuid.New().String()},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var restored WalkContext
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if restored.MailThreadID == nil || *restored.MailThreadID != threadID {
		t.Fatalf("MailThreadID = %v, want the request the walk answers", restored.MailThreadID)
	}
	if restored.MailVars["mail.subject"] != "Не приходит счёт" {
		t.Errorf("MailVars = %v, want the letter's placeholders back", restored.MailVars)
	}
	if restored.TaskID != nil {
		t.Error("a letter-triggered walk pauses with no task until the graph creates one")
	}

	// A context written before the mail fields existed.
	var old WalkContext
	if err := json.Unmarshal([]byte(`{"task_id":"`+taskID.String()+`"}`), &old); err != nil {
		t.Fatalf("an existing paused walk's context no longer parses: %v", err)
	}
	if old.MailThreadID != nil || len(old.MailVars) != 0 {
		t.Errorf("old context = %+v, want no mail fields invented for it", old)
	}
	// And nothing mail-less writes the new keys, so stored blobs keep their shape.
	blob, err := json.Marshal(WalkContext{TaskID: &taskID})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{"mail_thread_id", "mail_vars"} {
		if jsonHasKey(t, string(blob), key) {
			t.Errorf("a task-only context wrote %q: %s", key, blob)
		}
	}
}

// jsonHasKey answers whether one JSON object carries a top-level key.
func jsonHasKey(t *testing.T, blob, key string) bool {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(blob), &fields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	_, ok := fields[key]
	return ok
}
