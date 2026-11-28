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
type BlockSetting struct {
	BlockType string
	Enabled   bool
	UpdatedBy *uuid.UUID
	UpdatedAt time.Time
}

// BuiltinBlockTypes lists the blocks the registry can toggle: every built-in
// action type, in a stable order. Plugin-contributed types are not listed —
// the plugin's own enable/disable switch governs them.
func BuiltinBlockTypes() []string {
	return []string{
		string(ActionUpdateTask),
		string(ActionCreateTask),
		string(ActionAddComment),
		string(ActionNotify),
		string(ActionLinkTask),
		string(ActionTriggerAIAgent),
		string(ActionCallAPI),
		string(ActionWait),
		string(ActionUpdateSprint),
		string(ActionCompleteSprint),
		string(ActionDocautoParseScan),
		string(ActionDocautoFillForm),
	}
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
	// types (plugin actions) are always enabled here.
	Enabled(ctx context.Context, blockType string) (bool, error)
}
