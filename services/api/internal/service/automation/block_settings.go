package automationsvc

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
)

// BlockSettings implements automationdom.BlockSettingsService over the
// superadmin registry. Only built-in blocks are toggleable; plugin blocks keep
// their own enable switch.
type BlockSettings struct {
	repo automationdom.BlockSettingsRepository
}

// NewBlockSettings returns the registry service.
func NewBlockSettings(repo automationdom.BlockSettingsRepository) *BlockSettings {
	return &BlockSettings{repo: repo}
}

// List returns one entry per built-in block, in BuiltinBlockTypes order, plus
// any stored row for a type that is no longer built in (left visible so an
// administrator can still re-enable or inspect it) sorted after them.
func (s *BlockSettings) List(ctx context.Context) ([]*automationdom.BlockSetting, error) {
	stored, err := s.repo.ListBlockSettings(ctx)
	if err != nil {
		return nil, err
	}
	byType := make(map[string]*automationdom.BlockSetting, len(stored))
	for _, r := range stored {
		byType[r.BlockType] = r
	}
	known := automationdom.BuiltinBlockTypes()
	out := make([]*automationdom.BlockSetting, 0, len(known)+len(stored))
	for _, blockType := range known {
		if row, ok := byType[blockType]; ok {
			out = append(out, row)
			continue
		}
		out = append(out, &automationdom.BlockSetting{BlockType: blockType, Enabled: true})
	}
	var extra []*automationdom.BlockSetting
	for _, row := range stored {
		if !containsBlockType(known, row.BlockType) {
			extra = append(extra, row)
		}
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].BlockType < extra[j].BlockType })
	return append(out, extra...), nil
}

// Set enables or disables one built-in block.
func (s *BlockSettings) Set(ctx context.Context, blockType string, enabled bool, actorID uuid.UUID) (*automationdom.BlockSetting, error) {
	if !containsBlockType(automationdom.BuiltinBlockTypes(), blockType) {
		return nil, fmt.Errorf("%w: %q is not a toggleable block", automationdom.ErrNodeInvalidType, blockType)
	}
	return s.repo.SetBlockSetting(ctx, blockType, enabled, actorID)
}

// Enabled reports whether a block may be created or edited. Unknown types
// (plugin actions) are enabled. A registry read failure also reads as enabled:
// the switch is an administrative preference, and a transient database error
// must not make the builder read-only.
func (s *BlockSettings) Enabled(ctx context.Context, blockType string) (bool, error) {
	rows, err := s.repo.ListBlockSettings(ctx)
	if err != nil {
		return true, nil
	}
	for _, row := range rows {
		if row.BlockType == blockType {
			return row.Enabled, nil
		}
	}
	return true, nil
}

func containsBlockType(list []string, blockType string) bool {
	for _, item := range list {
		if item == blockType {
			return true
		}
	}
	return false
}
