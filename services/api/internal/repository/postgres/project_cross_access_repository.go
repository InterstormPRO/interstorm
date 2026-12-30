package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
)

// Cross-project allow-list (migration 000155): which target projects a site
// project may write tasks in, decided by a super admin. The rows are read on the
// task write paths, so the lookups are keyed on the (project, target, op) triple
// the unique index covers.
//
// A grant is a plain row with no soft delete: revoking removes it, so the hot
// path's existence check stays one index probe.

const crossAccessSelectCols = `id, project_id, target_project_id, op, created_by, created_at`

type crossAccessRecord struct {
	ID              string    `db:"id"`
	ProjectID       string    `db:"project_id"`
	TargetProjectID string    `db:"target_project_id"`
	Op              string    `db:"op"`
	CreatedBy       *string   `db:"created_by"`
	CreatedAt       time.Time `db:"created_at"`
}

func toCrossAccessEntity(rec *crossAccessRecord) (*projectdom.CrossAccess, error) {
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return nil, fmt.Errorf("cross access repo: parse id: %w", err)
	}
	projectID, err := uuid.Parse(rec.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("cross access repo: parse project id: %w", err)
	}
	targetID, err := uuid.Parse(rec.TargetProjectID)
	if err != nil {
		return nil, fmt.Errorf("cross access repo: parse target id: %w", err)
	}
	var createdBy *uuid.UUID
	if rec.CreatedBy != nil {
		if uid, err := uuid.Parse(*rec.CreatedBy); err == nil {
			createdBy = &uid
		}
	}
	return &projectdom.CrossAccess{
		ID:              id,
		ProjectID:       projectID,
		TargetProjectID: targetID,
		Op:              rec.Op,
		CreatedBy:       createdBy,
		CreatedAt:       rec.CreatedAt,
	}, nil
}

// ListCrossAccess returns the project's grants, newest first.
func (r *ProjectRepository) ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error) {
	var records []crossAccessRecord
	err := r.db.SelectContext(ctx, &records,
		`SELECT `+crossAccessSelectCols+` FROM project_cross_access WHERE project_id = $1 ORDER BY created_at DESC`,
		projectID.String())
	if err != nil {
		return nil, fmt.Errorf("cross access repo: list: %w", err)
	}
	out := make([]*projectdom.CrossAccess, 0, len(records))
	for i := range records {
		g, err := toCrossAccessEntity(&records[i])
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// GrantCrossAccess inserts one grant. The unique triple is the arbiter: an
// existing grant is read back unchanged rather than duplicated, so a repeated
// save of the same allow-list is idempotent.
func (r *ProjectRepository) GrantCrossAccess(ctx context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error) {
	op := grant.Op
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	var createdBy *string
	if grant.CreatedBy != nil {
		s := grant.CreatedBy.String()
		createdBy = &s
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO project_cross_access (id, project_id, target_project_id, op, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project_id, target_project_id, op) DO NOTHING`,
		grant.ID.String(), grant.ProjectID.String(), grant.TargetProjectID.String(), op, createdBy, grant.CreatedAt,
	)
	if err != nil {
		// 23514 on the not-self constraint is the service's own refusal
		// racing a hand-made row; 23503 is the target (or the project)
		// having vanished between the check and the insert.
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "ck_project_cross_access_not_self":
			return nil, projectdom.ErrCrossAccessSelf
		case errors.As(err, &pgErr) && pgErr.Code == "23503":
			return nil, projectdom.ErrCrossAccessTargetMissing
		}
		return nil, fmt.Errorf("cross access repo: grant: %w", err)
	}
	var record crossAccessRecord
	err = r.db.GetContext(ctx, &record,
		`SELECT `+crossAccessSelectCols+` FROM project_cross_access WHERE project_id = $1 AND target_project_id = $2 AND op = $3`,
		grant.ProjectID.String(), grant.TargetProjectID.String(), op)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectdom.ErrCrossAccessNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("cross access repo: read back grant: %w", err)
	}
	return toCrossAccessEntity(&record)
}

// RevokeCrossAccess removes one grant.
func (r *ProjectRepository) RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM project_cross_access WHERE project_id = $1 AND target_project_id = $2 AND op = $3`,
		projectID.String(), targetProjectID.String(), op)
	if err != nil {
		return fmt.Errorf("cross access repo: revoke: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return projectdom.ErrCrossAccessNotFound
	}
	return nil
}

// HasCrossAccess reports whether the project holds the grant.
func (r *ProjectRepository) HasCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error) {
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	var found bool
	err := r.db.GetContext(ctx, &found,
		`SELECT EXISTS (SELECT 1 FROM project_cross_access WHERE project_id = $1 AND target_project_id = $2 AND op = $3)`,
		projectID.String(), targetProjectID.String(), op)
	if err != nil {
		return false, fmt.Errorf("cross access repo: has: %w", err)
	}
	return found, nil
}

var _ projectdom.CrossAccessRepository = (*ProjectRepository)(nil)
