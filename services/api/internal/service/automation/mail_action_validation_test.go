package automationsvc

// The mail blocks' save-time contract. A mail node cannot be resolved against the
// database when it is written — the request it answers is named by a template and
// only exists while a walk runs — so what validation owns is whether the node is
// capable of finishing at all, and whether a draft stays savable while its author
// has not filled it in yet.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

func validateMail(t *testing.T, svc *Service, actionType automationdom.ActionType, cfg automationdom.ActionConfig, strict bool) error {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal %s config: %v", actionType, err)
	}
	return svc.validateActionConfig(context.TODO(), uuid.New(), actionType, raw, strict)
}

// TestMailWaitReplyRequiresItsDeadline: the deadline is the block's escape hatch.
// Without one a run waits for a letter that may never come and stays "running"
// forever — the exact debt the agent pause left behind, not to be repeated.
func TestMailWaitReplyRequiresItsDeadline(t *testing.T) {
	svc := &Service{}
	validate := func(cfg automationdom.ActionConfig, strict bool) error {
		return validateMail(t, svc, automationdom.ActionWaitMailReply, cfg, strict)
	}

	if err := validate(automationdom.ActionConfig{}, false); err != nil {
		t.Fatalf("an unfinished pause must stay savable as a draft, got %v", err)
	}
	if err := validate(automationdom.ActionConfig{}, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("activating a pause with no deadline err = %v, want ErrNodeConfigInvalid", err)
	}
	if err := validate(automationdom.ActionConfig{Mail: &automationdom.MailAction{WaitMinutes: intPtr(30)}}, true); err != nil {
		t.Fatalf("a pause with a deadline was refused: %v", err)
	}

	// A zero or negative deadline is not "no deadline" but a lie about one: the
	// walk would pause for a moment nobody asked for. Rejected at save time too.
	for _, minutes := range []int{0, -5} {
		cfg := automationdom.ActionConfig{Mail: &automationdom.MailAction{WaitMinutes: intPtr(minutes)}}
		if err := validate(cfg, false); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
			t.Errorf("wait_minutes = %d saved without complaint (%v), want it rejected even in a draft", minutes, err)
		}
	}

	// A deadline measured in years is a row nothing will ever sweep.
	tooLong := automationdom.ActionConfig{Mail: &automationdom.MailAction{WaitMinutes: intPtr(maxMailWaitMinutes + 1)}}
	if err := validate(tooLong, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Errorf("an unbounded deadline err = %v, want it rejected", err)
	}
	atLimit := automationdom.ActionConfig{Mail: &automationdom.MailAction{WaitMinutes: intPtr(maxMailWaitMinutes)}}
	if err := validate(atLimit, true); err != nil {
		t.Errorf("a deadline at the limit must be valid, got %v", err)
	}
}

// TestMailWaitReplyTakesNoTaskTarget mirrors the wait block: the pause resolves the
// request from the walk's own mail context, so a pinned task would be a knob that
// does nothing while looking like it selects what to wait for.
func TestMailWaitReplyTakesNoTaskTarget(t *testing.T) {
	svc := &Service{}
	foreign := uuid.New()
	target := automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &foreign}
	raw, err := json.Marshal(automationdom.ActionConfig{
		Mail:   &automationdom.MailAction{WaitMinutes: intPtr(30)},
		Target: &target,
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := svc.validateActionConfig(context.TODO(), uuid.New(), automationdom.ActionWaitMailReply, raw, false); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("a task target on a mail pause err = %v, want it refused even in a draft", err)
	}
}

// TestMailWaitReplyDoesNotRequireATask is what lets a letter start a graph at all:
// a mail-triggered run has no task, and a block that demanded one could only ever
// be reached by a task-triggered automation.
func TestMailWaitReplyDoesNotRequireATask(t *testing.T) {
	if automationdom.NodeRequiresTask(automationdom.KindAction, string(automationdom.ActionWaitMailReply)) {
		t.Fatal("mail_wait_reply requires a task, so a mail-triggered graph could never pause")
	}
}

func intPtr(v int) *int { return &v }

// blockRegistryStub is the superadmin's registry as this test needs it: one answer
// per block type, no storage.
type blockRegistryStub struct{ disabled map[string]bool }

func (b blockRegistryStub) List(context.Context) ([]*automationdom.BlockSetting, error) {
	return nil, nil
}

func (b blockRegistryStub) Set(_ context.Context, blockType string, enabled bool, _ uuid.UUID) (*automationdom.BlockSetting, error) {
	return &automationdom.BlockSetting{BlockType: blockType, Enabled: enabled}, nil
}

func (b blockRegistryStub) Enabled(_ context.Context, blockType string) (bool, error) {
	return !b.disabled[blockType], nil
}

// TestMailBlocksObeyTheRegistry is the reason registering a block in BuiltinBlocks is
// the whole admin story: a retired mail block is refused at save time rather than
// sitting on the canvas doing work nobody authorized. All three mail blocks, including
// the trigger — a graph nobody can switch off is a graph nobody can stop.
func TestMailBlocksObeyTheRegistry(t *testing.T) {
	svc := (&Service{}).WithBlockSettings(blockRegistryStub{disabled: map[string]bool{
		string(automationdom.TriggerMailNewMessage): true,
		string(automationdom.ActionSendMail):        true,
		string(automationdom.ActionWaitMailReply):   true,
	}})
	for _, blockType := range []string{
		string(automationdom.TriggerMailNewMessage),
		string(automationdom.ActionSendMail),
		string(automationdom.ActionWaitMailReply),
	} {
		err := svc.validateNodeTypeAndConfig(context.TODO(), uuid.New(), automationdom.KindAction, blockType, json.RawMessage(`{}`), false)
		if !errors.Is(err, automationdom.ErrBlockDisabled) {
			t.Errorf("%s saved with err = %v, want ErrBlockDisabled", blockType, err)
		}
	}
}

// TestMailSendNeedsRecipientsOrARequest is the block's minimum: a letter with nobody
// addressed and nothing to answer cannot arrive anywhere. Checked at activate time, so
// an author can still place and name the node before deciding who reads it.
func TestMailSendNeedsRecipientsOrARequest(t *testing.T) {
	svc := &Service{}
	validate := func(cfg automationdom.MailAction, strict bool) error {
		return validateMail(t, svc, automationdom.ActionSendMail, automationdom.ActionConfig{Mail: &cfg}, strict)
	}
	empty := automationdom.MailAction{Text: "hello"}

	if err := validate(empty, false); err != nil {
		t.Fatalf("an unfinished letter must stay savable, got %v", err)
	}
	if err := validate(empty, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Errorf("activating a letter with no recipient and no request err = %v, want ErrNodeConfigInvalid", err)
	}
	// Either half answers it: a name in the To field, or a request to write back to.
	if err := validate(automationdom.MailAction{Text: "hello", To: []string{"{{mail.sender}}"}}, true); err != nil {
		t.Errorf("a letter addressed by template was refused: %v", err)
	}
	thread := "{{mail.thread_id}}"
	if err := validate(automationdom.MailAction{Text: "hello", ThreadID: &thread}, true); err != nil {
		t.Errorf("a letter answering the walk's request was refused: %v", err)
	}
}

// TestMailSendBoundsAreTheMailServices: an automation must not accept a node that the
// mail service will refuse at send time, because the failure would surface as a red run
// step days later rather than as a message on the canvas.
func TestMailSendBoundsAreTheMailServices(t *testing.T) {
	svc := &Service{}
	validate := func(cfg automationdom.MailAction) error {
		return validateMail(t, svc, automationdom.ActionSendMail, automationdom.ActionConfig{Mail: &cfg}, true)
	}
	base := automationdom.MailAction{Text: "hello", To: []string{"client@acme.test"}}
	if err := validate(base); err != nil {
		t.Fatalf("a plain letter was refused: %v", err)
	}

	silent := automationdom.MailAction{To: []string{"client@acme.test"}, HTML: "   "}
	if err := validate(silent); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Errorf("a bodyless letter err = %v, want it refused", err)
	}
	longKey := base
	longKey.IdempotencyKey = strings.Repeat("k", maildom.MaxIdempotencyKeyLength+1)
	if err := validate(longKey); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Errorf("an over-long idempotency key err = %v, want it refused at save time", err)
	}
	longRecipient := automationdom.MailAction{Text: "hello", To: []string{strings.Repeat("a", maildom.MaxEmailLength+1)}}
	if err := validate(longRecipient); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Errorf("an over-long recipient err = %v, want it refused", err)
	}
}

// TestMailSendTakesNoTaskTarget: the block resolves its recipients from the letter, not
// from a task, so the picker would offer a choice the run ignores.
func TestMailSendTakesNoTaskTarget(t *testing.T) {
	svc := &Service{}
	foreign := uuid.New()
	raw, err := json.Marshal(automationdom.ActionConfig{Mail: &automationdom.MailAction{
		Text: "hello", To: []string{"client@acme.test"},
	}, Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &foreign}})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := svc.validateActionConfig(context.TODO(), uuid.New(), automationdom.ActionSendMail, raw, false); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("a task target on a mail send err = %v, want it refused", err)
	}
}

// TestMailSendDoesNotRequireATask: the whole point of the block is to answer a letter in
// a graph that a letter started, and such a run has no task.
func TestMailSendDoesNotRequireATask(t *testing.T) {
	if automationdom.NodeRequiresTask(automationdom.KindAction, string(automationdom.ActionSendMail)) {
		t.Fatal("mail_send requires a task, so no inbound-letter automation could ever answer")
	}
}

// TestMailSendBlockIsRegistered: an unregistered block is invisible to the palette and
// rejected at save time, so this is the line that makes the feature reachable at all.
func TestMailSendBlockIsRegistered(t *testing.T) {
	want := map[string]bool{
		string(automationdom.TriggerMailNewMessage): false,
		string(automationdom.ActionSendMail):        false,
		string(automationdom.ActionWaitMailReply):   false,
	}
	for _, b := range automationdom.BuiltinBlocks() {
		if _, ok := want[b.Type]; ok {
			want[b.Type] = true
		}
	}
	for blockType, seen := range want {
		if !seen {
			t.Errorf("%s is missing from BuiltinBlocks", blockType)
		}
	}
}
