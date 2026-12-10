package automationdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// BlockSetting is one row of the superadmin block registry
// (automation_block_settings, migration 000112). A missing row means
// "enabled": the switch exists to take a block away, not to configure every
// block that ships.
//
// Kind is not stored: it is filled in by the registry service from
// BuiltinBlocks so the admin screen can group the switches the same way the
// builder groups its palette. A stored row whose type is no longer built in
// carries an empty Kind.
type BlockSetting struct {
	BlockType string
	Kind      Kind
	Enabled   bool
	UpdatedBy *uuid.UUID
	UpdatedAt time.Time
}

// BlockInfo is one toggleable built-in block: the node type and the kind of
// node it creates.
type BlockInfo struct {
	Type string
	Kind Kind
}

// BuiltinBlocks lists every block the registry can toggle, grouped the way
// the builder shows them: triggers first, then conditions, then actions, each
// in its declaration order. Plugin-contributed types are not listed — the
// plugin's own enable/disable switch governs them.
func BuiltinBlocks() []BlockInfo {
	return []BlockInfo{
		// Triggers.
		{Type: string(TriggerStatusChanged), Kind: KindTrigger},
		{Type: string(TriggerTaskCreated), Kind: KindTrigger},
		{Type: string(TriggerAssigneeChanged), Kind: KindTrigger},
		{Type: string(TriggerPriorityChanged), Kind: KindTrigger},
		{Type: string(TriggerTagAdded), Kind: KindTrigger},
		{Type: string(TriggerFieldChanged), Kind: KindTrigger},
		{Type: string(TriggerDueDateReached), Kind: KindTrigger},
		{Type: string(TriggerChildChanged), Kind: KindTrigger},
		{Type: string(TriggerCommentAdded), Kind: KindTrigger},
		{Type: string(TriggerLinkAdded), Kind: KindTrigger},
		{Type: string(TriggerAttachmentAdded), Kind: KindTrigger},
		{Type: string(TriggerPredecessorDone), Kind: KindTrigger},
		{Type: string(TriggerCron), Kind: KindTrigger},
		{Type: string(TriggerAPITrigger), Kind: KindTrigger},
		{Type: string(TriggerSprintCreated), Kind: KindTrigger},
		{Type: string(TriggerSprintStarted), Kind: KindTrigger},
		{Type: string(TriggerSprintCompleted), Kind: KindTrigger},
		{Type: string(TriggerSprintDeleted), Kind: KindTrigger},
		{Type: string(TriggerMailNewMessage), Kind: KindTrigger},
		// Conditions.
		{Type: ConditionNodeType, Kind: KindCondition},
		{Type: JevConditionNodeType, Kind: KindCondition},
		// Actions.
		{Type: string(ActionUpdateTask), Kind: KindAction},
		{Type: string(ActionCreateTask), Kind: KindAction},
		{Type: string(ActionAddComment), Kind: KindAction},
		{Type: string(ActionNotify), Kind: KindAction},
		{Type: string(ActionLinkTask), Kind: KindAction},
		{Type: string(ActionTriggerAIAgent), Kind: KindAction},
		{Type: string(ActionCallAPI), Kind: KindAction},
		{Type: string(ActionWait), Kind: KindAction},
		{Type: string(ActionUpdateSprint), Kind: KindAction},
		{Type: string(ActionCompleteSprint), Kind: KindAction},
		{Type: string(ActionDocautoParseScan), Kind: KindAction},
		{Type: string(ActionDocautoFillForm), Kind: KindAction},
		{Type: string(ActionDocautoVerifyDocument), Kind: KindAction},
		{Type: string(ActionDocautoSendDocument), Kind: KindAction},
		{Type: string(ActionDriveFolderFiles), Kind: KindAction},
		{Type: string(ActionWaitMailReply), Kind: KindAction},
		{Type: string(ActionSendMail), Kind: KindAction},
	}
}

// BuiltinBlockTypes lists the type of every toggleable block, in
// BuiltinBlocks order.
func BuiltinBlockTypes() []string {
	blocks := BuiltinBlocks()
	out := make([]string, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, b.Type)
	}
	return out
}

// BlockSettingsRepository persists the registry rows.
type BlockSettingsRepository interface {
	// ListBlockSettings returns every stored row.
	ListBlockSettings(ctx context.Context) ([]*BlockSetting, error)
	// SetBlockSetting upserts one row and returns it.
	SetBlockSetting(ctx context.Context, blockType string, enabled bool, updatedBy uuid.UUID) (*BlockSetting, error)
}

// BlockSettingsService is the admin-facing registry plus the read side the
// automation service uses to reject disabled blocks.
type BlockSettingsService interface {
	// List returns one entry per built-in block; blocks without a row are
	// reported enabled.
	List(ctx context.Context) ([]*BlockSetting, error)
	// Set enables or disables one block.
	Set(ctx context.Context, blockType string, enabled bool, actorID uuid.UUID) (*BlockSetting, error)
	// Enabled reports whether a block may be created or edited. Unknown
	// types (plugin blocks) are always enabled here.
	Enabled(ctx context.Context, blockType string) (bool, error)
}
