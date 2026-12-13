package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

// ── Protocol templates (migration 000110) ───────────────────────────────────

type protocolTemplateRecord struct {
	ID          string    `db:"id"`
	ProjectID   string    `db:"project_id"`
	Name        string    `db:"name"`
	Description string    `db:"description"`
	Instruction string    `db:"instruction"`
	Sections    []byte    `db:"sections"`
	IsDefault   bool      `db:"is_default"`
	CreatedBy   *string   `db:"created_by"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

const protocolTemplateColumns = `id, project_id, name, description, instruction, sections, is_default, created_by, created_at, updated_at`

func protocolTemplateFromRecord(r *protocolTemplateRecord) (*meetingdom.ProtocolTemplate, error) {
	sections := []meetingdom.ProtocolSection{}
	if len(r.Sections) > 0 && string(r.Sections) != "null" {
		if err := json.Unmarshal(r.Sections, &sections); err != nil {
			return nil, fmt.Errorf("meeting repo: decode protocol template sections: %w", err)
		}
	}
	return &meetingdom.ProtocolTemplate{
		ID: mustParseUUID(r.ID), ProjectID: mustParseUUID(r.ProjectID), Name: r.Name,
		Description: r.Description, Instruction: r.Instruction, Sections: sections, IsDefault: r.IsDefault,
		CreatedBy: stringPtrToUUIDPtr(r.CreatedBy), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}, nil
}

func (r *MeetingRepository) ListProtocolTemplates(ctx context.Context, projectID uuid.UUID) ([]*meetingdom.ProtocolTemplate, error) {
	var rows []protocolTemplateRecord
	if err := r.db.SelectContext(ctx, &rows, `SELECT `+protocolTemplateColumns+`
		FROM meeting_protocol_templates WHERE project_id=$1 ORDER BY is_default DESC, lower(name), id`, projectID.String()); err != nil {
		return nil, fmt.Errorf("meeting repo: list protocol templates: %w", err)
	}
	out := make([]*meetingdom.ProtocolTemplate, 0, len(rows))
	for i := range rows {
		t, err := protocolTemplateFromRecord(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (r *MeetingRepository) FindProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) (*meetingdom.ProtocolTemplate, error) {
	var row protocolTemplateRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+protocolTemplateColumns+`
		FROM meeting_protocol_templates WHERE project_id=$1 AND id=$2`, projectID.String(), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrProtocolTemplateNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find protocol template: %w", err)
	}
	return protocolTemplateFromRecord(&row)
}

func (r *MeetingRepository) FindDefaultProtocolTemplate(ctx context.Context, projectID uuid.UUID) (*meetingdom.ProtocolTemplate, error) {
	var row protocolTemplateRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+protocolTemplateColumns+`
		FROM meeting_protocol_templates WHERE project_id=$1 AND is_default`, projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find default protocol template: %w", err)
	}
	return protocolTemplateFromRecord(&row)
}

func (r *MeetingRepository) CreateProtocolTemplate(ctx context.Context, t *meetingdom.ProtocolTemplate) error {
	sections, err := json.Marshal(t.Sections)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO meeting_protocol_templates
		(id, project_id, name, description, instruction, sections, is_default, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`,
		t.ID.String(), t.ProjectID.String(), t.Name, t.Description, t.Instruction, sections,
		t.IsDefault, uuidPtrToStringPtr(t.CreatedBy), t.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return meetingdom.ErrProtocolTemplateNameTaken
	}
	if err != nil {
		return fmt.Errorf("meeting repo: create protocol template: %w", err)
	}
	return nil
}

func (r *MeetingRepository) UpdateProtocolTemplate(ctx context.Context, t *meetingdom.ProtocolTemplate) error {
	sections, err := json.Marshal(t.Sections)
	if err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `UPDATE meeting_protocol_templates SET
		name=$3, description=$4, instruction=$5, sections=$6, is_default=$7, updated_at=NOW()
		WHERE project_id=$1 AND id=$2`,
		t.ProjectID.String(), t.ID.String(), t.Name, t.Description, t.Instruction, sections, t.IsDefault)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return meetingdom.ErrProtocolTemplateNameTaken
	}
	if err != nil {
		return fmt.Errorf("meeting repo: update protocol template: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrProtocolTemplateNotFound
	}
	return nil
}

func (r *MeetingRepository) DeleteProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM meeting_protocol_templates WHERE project_id=$1 AND id=$2`,
		projectID.String(), id.String())
	if err != nil {
		return fmt.Errorf("meeting repo: delete protocol template: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrProtocolTemplateNotFound
	}
	return nil
}

// SetDefaultProtocolTemplate clears the previous default and promotes id in one
// transaction; the partial unique index would reject a second default.
func (r *MeetingRepository) SetDefaultProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE meeting_protocol_templates SET is_default=FALSE, updated_at=NOW()
		WHERE project_id=$1 AND is_default`, projectID.String()); err != nil {
		return fmt.Errorf("meeting repo: clear default protocol template: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE meeting_protocol_templates SET is_default=TRUE, updated_at=NOW()
		WHERE project_id=$1 AND id=$2`, projectID.String(), id.String())
	if err != nil {
		return fmt.Errorf("meeting repo: set default protocol template: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrProtocolTemplateNotFound
	}
	return tx.Commit()
}

// ── On-demand protocol generation ───────────────────────────────────────────

func (r *MeetingRepository) QueueProtocolGeneration(ctx context.Context, meetingID uuid.UUID, templateID *uuid.UUID, actorID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_generation_status='queued',
		protocol_template_id=$2, protocol_generation_notice='', protocol_generation_attempts=0,
		protocol_requested_by=$3, updated_at=NOW()
		WHERE id=$1 AND deleted_at IS NULL AND transcription_status='ready'
		  AND protocol_generation_status NOT IN ('queued', 'running')`,
		meetingID.String(), uuidPtrToStringPtr(templateID), actorID.String())
	if err != nil {
		return fmt.Errorf("meeting repo: queue protocol generation: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrProtocolBusy
	}
	return nil
}

func (r *MeetingRepository) ClaimProtocolGeneration(ctx context.Context) (*meetingdom.Meeting, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var row meetingRecord
	err = tx.GetContext(ctx, &row, `SELECT `+meetingColumns+` FROM meetings
		WHERE deleted_at IS NULL AND protocol_generation_status='queued'
		ORDER BY updated_at, id
		FOR UPDATE SKIP LOCKED LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: claim protocol generation: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meetings SET protocol_generation_status='running',
		protocol_generation_attempts=protocol_generation_attempts+1, updated_at=NOW() WHERE id=$1`, row.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m, err := meetingFromRecord(&row)
	if err != nil {
		return nil, err
	}
	m.ProtocolGenerationStatus = meetingdom.ProtocolGenerationRunning
	m.ProtocolGenerationAttempts++
	return m, nil
}

// ReclaimStaleProtocolGeneration fails a generation whose worker died. Without
// it a crashed replica would leave the meeting 'running' forever, which the
// service reports as busy and the organizer can never retry.
func (r *MeetingRepository) ReclaimStaleProtocolGeneration(ctx context.Context, staleBefore time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_generation_status='failed',
		protocol_generation_notice='generation was interrupted; request it again', updated_at=NOW()
		WHERE protocol_generation_status='running' AND updated_at < $1`, staleBefore)
	if err != nil {
		return 0, fmt.Errorf("meeting repo: reclaim stale protocol generation: %w", err)
	}
	n, _ := result.RowsAffected()
	return n, nil
}

func (r *MeetingRepository) SetProtocolGenerationResult(ctx context.Context, meetingID uuid.UUID, templateID *uuid.UUID, markdown, notice string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_markdown=$2, protocol_template_id=$3,
		protocol_generation_status='ready', protocol_generation_notice=$4, updated_at=NOW() WHERE id=$1`,
		meetingID.String(), markdown, uuidPtrToStringPtr(templateID), notice)
	if err != nil {
		return fmt.Errorf("meeting repo: save protocol generation result: %w", err)
	}
	return nil
}

func (r *MeetingRepository) FailProtocolGeneration(ctx context.Context, meetingID uuid.UUID, reason string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_generation_status='failed',
		protocol_generation_notice=$2, updated_at=NOW() WHERE id=$1`, meetingID.String(), reason)
	if err != nil {
		return fmt.Errorf("meeting repo: fail protocol generation: %w", err)
	}
	return nil
}

// ── Admin-managed providers (migration 000109) ──────────────────────────────

func (r *MeetingRepository) GetMeetingProviderSettings(ctx context.Context) (*meetingdom.ProviderSettings, error) {
	var row struct {
		STTBaseURL          string    `db:"stt_base_url"`
		STTAPIKeyCiphertext *string   `db:"stt_api_key_ciphertext"`
		STTModel            string    `db:"stt_model"`
		STTLanguage         string    `db:"stt_language"`
		LLMBaseURL          string    `db:"llm_base_url"`
		LLMAPIKeyCiphertext *string   `db:"llm_api_key_ciphertext"`
		LLMModel            string    `db:"llm_model"`
		UpdatedBy           *string   `db:"updated_by"`
		UpdatedAt           time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT stt_base_url, stt_api_key_ciphertext, stt_model, stt_language,
		llm_base_url, llm_api_key_ciphertext, llm_model, updated_by, updated_at
		FROM meeting_provider_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		return &meetingdom.ProviderSettings{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: get provider settings: %w", err)
	}
	return &meetingdom.ProviderSettings{
		STTBaseURL: row.STTBaseURL, STTAPIKeyCiphertext: row.STTAPIKeyCiphertext,
		STTModel: row.STTModel, STTLanguage: row.STTLanguage,
		LLMBaseURL: row.LLMBaseURL, LLMAPIKeyCiphertext: row.LLMAPIKeyCiphertext, LLMModel: row.LLMModel,
		UpdatedBy: stringPtrToUUIDPtr(row.UpdatedBy), UpdatedAt: row.UpdatedAt,
	}, nil
}

// SaveMeetingSTTSettings writes only the transcription block, so saving it
// never blanks the protocol provider and vice versa.
func (r *MeetingRepository) SaveMeetingSTTSettings(ctx context.Context, s *meetingdom.ProviderSettings) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meeting_provider_settings SET
		stt_base_url=$1, stt_api_key_ciphertext=$2, stt_model=$3, stt_language=$4,
		updated_by=$5, updated_at=NOW() WHERE id`,
		s.STTBaseURL, s.STTAPIKeyCiphertext, s.STTModel, s.STTLanguage, uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("meeting repo: save stt settings: %w", err)
	}
	return nil
}

func (r *MeetingRepository) SaveMeetingLLMSettings(ctx context.Context, s *meetingdom.ProviderSettings) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meeting_provider_settings SET
		llm_base_url=$1, llm_api_key_ciphertext=$2, llm_model=$3,
		updated_by=$4, updated_at=NOW() WHERE id`,
		s.LLMBaseURL, s.LLMAPIKeyCiphertext, s.LLMModel, uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("meeting repo: save llm settings: %w", err)
	}
	return nil
}
