package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// apiCallColumns is the journal projection: everything about a call except its
// response body. The body has its own read (GetCallBody) because it is guarded
// by a narrower permission than the metadata, and keeping it out of the shared
// column list is what makes accidentally serving it impossible.
const apiCallColumns = `id, project_id, automation_id, node_id, kind, dedup_key, run_id, status,
	attempts, duplicate_count, method, host, path, response_status, last_error, expires_at,
	body_expires_at, created_at, updated_at,
	(response_body <> '' AND (body_expires_at IS NULL OR body_expires_at > NOW())) AS has_body`

// apiCallRecord is the sqlx model of one automation_api_calls row.
type apiCallRecord struct {
	ID             string     `db:"id"`
	ProjectID      string     `db:"project_id"`
	AutomationID   string     `db:"automation_id"`
	NodeID         string     `db:"node_id"`
	Kind           string     `db:"kind"`
	DedupKey       string     `db:"dedup_key"`
	RunID          *string    `db:"run_id"`
	Status         string     `db:"status"`
	Attempts       int        `db:"attempts"`
	DuplicateCount int        `db:"duplicate_count"`
	Method         string     `db:"method"`
	Host           string     `db:"host"`
	Path           string     `db:"path"`
	ResponseStatus *int       `db:"response_status"`
	LastError      string     `db:"last_error"`
	ExpiresAt      time.Time  `db:"expires_at"`
	BodyExpiresAt  *time.Time `db:"body_expires_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	HasBody        bool       `db:"has_body"`
}

func apiCallToEntity(r *apiCallRecord) (*automationdom.APICall, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("api call repo: parse id %q: %w", r.ID, err)
	}
	projectID, err := uuid.Parse(r.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("api call repo: parse project_id %q: %w", r.ProjectID, err)
	}
	automationID, err := uuid.Parse(r.AutomationID)
	if err != nil {
		return nil, fmt.Errorf("api call repo: parse automation_id %q: %w", r.AutomationID, err)
	}
	nodeID, err := uuid.Parse(r.NodeID)
	if err != nil {
		return nil, fmt.Errorf("api call repo: parse node_id %q: %w", r.NodeID, err)
	}
	out := &automationdom.APICall{
		ID:             id,
		ProjectID:      projectID,
		AutomationID:   automationID,
		NodeID:         nodeID,
		Kind:           automationdom.APICallKind(r.Kind),
		DedupKey:       r.DedupKey,
		Status:         automationdom.APICallStatus(r.Status),
		Attempts:       r.Attempts,
		Duplicates:     r.DuplicateCount,
		Method:         r.Method,
		Host:           r.Host,
		Path:           r.Path,
		ResponseStatus: r.ResponseStatus,
		LastError:      r.LastError,
		ExpiresAt:      r.ExpiresAt,
		BodyExpiresAt:  r.BodyExpiresAt,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
		HasBody:        r.HasBody,
	}
	if r.RunID != nil {
		runID, err := uuid.Parse(*r.RunID)
		if err != nil {
			return nil, fmt.Errorf("api call repo: parse run_id %q: %w", *r.RunID, err)
		}
		out.RunID = &runID
	}
	return out, nil
}

// AutomationAPICallRepository is the sqlx implementation of
// automationdom.APICallLedger over automation_api_calls (migration 000122).
type AutomationAPICallRepository struct {
	db *sqlx.DB
}

// NewAutomationAPICallRepository returns a new AutomationAPICallRepository.
func NewAutomationAPICallRepository(db *sqlx.DB) *AutomationAPICallRepository {
	return &AutomationAPICallRepository{db: db}
}

// claimSQL takes the row for (node_id, dedup_key) in one statement.
//
// ON CONFLICT DO UPDATE's WHERE is the whole policy: a row may be retaken only
// when the previous attempt definitively failed, or when its suppression window
// has passed. 'unknown' is absent from the predicate's "failed" branch, so a
// call whose outcome nobody can prove is not retried automatically — it becomes
// claimable only once its (longer) hold expires. The window cannot live in a
// partial unique index instead, because Postgres rejects now() there as
// non-immutable; this is why expires_at is a column the claim reads.
const claimSQL = `
	INSERT INTO automation_api_calls
		(id, project_id, automation_id, node_id, kind, dedup_key, run_id, status, attempts,
		 method, host, path, expires_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', 1, $8, $9, $10, $11)
	ON CONFLICT (node_id, dedup_key) DO UPDATE SET
		run_id       = EXCLUDED.run_id,
		status       = 'pending',
		attempts     = automation_api_calls.attempts + 1,
		method       = EXCLUDED.method,
		host         = EXCLUDED.host,
		path         = EXCLUDED.path,
		last_error   = '',
		expires_at   = EXCLUDED.expires_at,
		updated_at   = NOW()
	WHERE automation_api_calls.status = 'failed' OR automation_api_calls.expires_at < NOW()
	RETURNING id, attempts`

// claimOnce runs one claim attempt and reports whether the insert path won.
func (r *AutomationAPICallRepository) claimOnce(ctx context.Context, in automationdom.APICallClaim) (uuid.UUID, int, bool, error) {
	var claimed string
	var attempts int
	err := r.db.QueryRowxContext(ctx, claimSQL,
		in.ID.String(), in.ProjectID.String(), in.AutomationID.String(), in.NodeID.String(),
		string(in.Kind), in.DedupKey, in.RunID.String(), in.Method, in.Host, in.Path, in.ExpiresAt,
	).Scan(&claimed, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, 0, false, nil
	}
	if err != nil {
		return uuid.Nil, 0, false, fmt.Errorf("api call repo: claim: %w", err)
	}
	id, err := uuid.Parse(claimed)
	if err != nil {
		return uuid.Nil, 0, false, fmt.Errorf("api call repo: parse claimed id %q: %w", claimed, err)
	}
	return id, attempts, true, nil
}

// Claim implements automationdom.APICallLedger.
func (r *AutomationAPICallRepository) Claim(ctx context.Context, in automationdom.APICallClaim) (*automationdom.ClaimResult, error) {
	// Two passes, not a loop: the second claim only becomes reachable when the
	// existing row is deleted concurrently (a node delete cascades its ledger),
	// and re-running the insert after the losing read is what makes that race
	// end in a claim rather than in a spurious duplicate.
	for attempt := 0; attempt < 2; attempt++ {
		id, attempts, granted, err := r.claimOnce(ctx, in)
		if err != nil {
			return nil, err
		}
		if granted {
			return &automationdom.ClaimResult{
				Outcome:  automationdom.ClaimGranted,
				CallID:   id,
				DedupKey: in.DedupKey,
				Status:   automationdom.APICallPending,
				Attempts: attempts,
			}, nil
		}

		var rec apiCallRecord
		err = r.db.QueryRowxContext(ctx,
			`SELECT `+apiCallColumns+` FROM automation_api_calls WHERE node_id = $1 AND dedup_key = $2`,
			in.NodeID.String(), in.DedupKey,
		).StructScan(&rec)
		if errors.Is(err, sql.ErrNoRows) {
			// The row vanished between the two statements.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("api call repo: read losing claim: %w", err)
		}
		existing, err := apiCallToEntity(&rec)
		if err != nil {
			return nil, err
		}
		// Every refused claim is counted, so the journal shows how many runs
		// the ledger stopped — including the ones refused for 'unknown'.
		if _, err := r.db.ExecContext(ctx,
			`UPDATE automation_api_calls SET duplicate_count = duplicate_count + 1, updated_at = NOW() WHERE id = $1`,
			existing.ID); err != nil {
			return nil, fmt.Errorf("api call repo: count duplicate: %w", err)
		}
		outcome := automationdom.ClaimDuplicate
		if existing.Status == automationdom.APICallUnknown {
			outcome = automationdom.ClaimBlocked
		}
		return &automationdom.ClaimResult{
			Outcome:  outcome,
			CallID:   existing.ID,
			DedupKey: existing.DedupKey,
			Status:   existing.Status,
			Attempts: existing.Attempts,
		}, nil
	}
	return nil, fmt.Errorf("api call repo: claim of node %s key %q raced with a delete", in.NodeID, in.DedupKey)
}

// markBodySet is the shared tail of the three terminal marks: $4 is the answer,
// $5 how long it is kept. An empty answer also clears the expiry, so a row can
// never claim to hold a body it does not have — which is what makes the list
// projection's has_body flag trustworthy without reading the body column. All
// three marks number their parameters the same way ($1 id, $2 the reason or
// status, $3 run, $4/$5 the body) so the tail can be reused verbatim.
//
// The explicit cast on $5 is not decoration: a node that did not opt in to
// keeping the answer sends a NULL timestamp, and Postgres describes that
// parameter as text — which it then refuses to store in a timestamptz column.
// Every node that left the answer out would have failed its own mark.
const markBodySet = `response_body = $4, body_expires_at = CASE WHEN $4 = '' THEN NULL ELSE $5::timestamptz END`

// MarkSent records the callee's answer. run_id is refreshed rather than
// cleared: the journal's "what did this run send" read needs it, and the row's
// claimability is decided by status and expires_at, not by who holds it.
func (r *AutomationAPICallRepository) MarkSent(ctx context.Context, id, runID uuid.UUID, statusCode int, responseBody string, bodyExpiresAt *time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE automation_api_calls
		SET status = 'sent', response_status = $2, run_id = $3, last_error = '', updated_at = NOW(),
		    `+markBodySet+`
		WHERE id = $1`,
		id.String(), statusCode, runID.String(), responseBody, bodyExpiresAt)
	if err != nil {
		return fmt.Errorf("api call repo: mark sent: %w", err)
	}
	return nil
}

// MarkFailed releases the key at once: the next run may retry, because this one
// was refused before anything was accepted.
func (r *AutomationAPICallRepository) MarkFailed(ctx context.Context, id, runID uuid.UUID, errText, responseBody string, bodyExpiresAt *time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE automation_api_calls
		SET status = 'failed', last_error = $2, run_id = $3, updated_at = NOW(),
		    `+markBodySet+`
		WHERE id = $1`,
		id.String(), truncateAPICallError(errText), runID.String(), responseBody, bodyExpiresAt)
	if err != nil {
		return fmt.Errorf("api call repo: mark failed: %w", err)
	}
	return nil
}

// MarkUnknown holds the key for APICallUnknownHold, which is the point of the
// status: the caller must not decide by retrying.
func (r *AutomationAPICallRepository) MarkUnknown(ctx context.Context, id, runID uuid.UUID, errText, responseBody string, bodyExpiresAt *time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE automation_api_calls
		SET status = 'unknown', last_error = $2, run_id = $3, expires_at = $6, updated_at = NOW(),
		    `+markBodySet+`
		WHERE id = $1`,
		id.String(), truncateAPICallError(errText), runID.String(), responseBody, bodyExpiresAt,
		time.Now().Add(automationdom.APICallUnknownHold))
	if err != nil {
		return fmt.Errorf("api call repo: mark unknown: %w", err)
	}
	return nil
}

// GetCall reads one row's metadata.
func (r *AutomationAPICallRepository) GetCall(ctx context.Context, projectID, id uuid.UUID) (*automationdom.APICall, error) {
	var rec apiCallRecord
	err := r.db.QueryRowxContext(ctx,
		`SELECT `+apiCallColumns+` FROM automation_api_calls WHERE id = $1 AND project_id = $2`,
		id.String(), projectID.String(),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, automationdom.ErrAPICallNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("api call repo: get: %w", err)
	}
	return apiCallToEntity(&rec)
}

// ListCalls reads the journal, newest first, without response bodies.
func (r *AutomationAPICallRepository) ListCalls(ctx context.Context, f automationdom.APICallFilter) ([]*automationdom.APICall, error) {
	args := []any{f.ProjectID.String()}
	where := []string{"project_id = $1"}
	if f.AutomationID != uuid.Nil {
		args = append(args, f.AutomationID.String())
		where = append(where, fmt.Sprintf("automation_id = $%d", len(args)))
	}
	if f.NodeID != uuid.Nil {
		args = append(args, f.NodeID.String())
		where = append(where, fmt.Sprintf("node_id = $%d", len(args)))
	}
	if f.RunID != uuid.Nil {
		args = append(args, f.RunID.String())
		where = append(where, fmt.Sprintf("run_id = $%d", len(args)))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	if f.Kind != "" {
		args = append(args, string(f.Kind))
		where = append(where, fmt.Sprintf("kind = $%d", len(args)))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit, f.Offset)
	query := `SELECT ` + apiCallColumns + ` FROM automation_api_calls WHERE ` +
		strings.Join(where, " AND ") +
		fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args))

	var recs []apiCallRecord
	if err := r.db.SelectContext(ctx, &recs, query, args...); err != nil {
		return nil, fmt.Errorf("api call repo: list: %w", err)
	}
	out := make([]*automationdom.APICall, 0, len(recs))
	for i := range recs {
		call, err := apiCallToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, call)
	}
	return out, nil
}

// GetCallBody reads one row's stored response body. It is a separate statement
// from every other read so the body cannot ride along on a metadata response.
func (r *AutomationAPICallRepository) GetCallBody(ctx context.Context, projectID, id uuid.UUID) (string, *time.Time, error) {
	var body string
	var expiresAt *time.Time
	err := r.db.QueryRowxContext(ctx,
		`SELECT response_body, body_expires_at FROM automation_api_calls WHERE id = $1 AND project_id = $2`,
		id.String(), projectID.String(),
	).Scan(&body, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, automationdom.ErrAPICallNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("api call repo: get body: %w", err)
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		// Past its own retention the body is gone even though the row is not:
		// reporting the empty string would make the screen say "empty answer".
		return "", nil, nil
	}
	return body, expiresAt, nil
}

// Reset moves an unresolved row back to claimable after a human checked what
// actually happened. A 'sent' row is refused — see ErrAPICallResetRefused.
func (r *AutomationAPICallRepository) Reset(ctx context.Context, projectID, id uuid.UUID, reason string) (*automationdom.APICall, error) {
	var rec apiCallRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE automation_api_calls
		SET status = 'failed', last_error = $3, expires_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND project_id = $2 AND status <> 'sent'
		RETURNING `+apiCallColumns,
		id.String(), projectID.String(), truncateAPICallError(reason),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		// Either the row is not this project's or it is already 'sent'; read it
		// to tell the two apart instead of guessing.
		if _, getErr := r.GetCall(ctx, projectID, id); getErr != nil {
			return nil, getErr
		}
		return nil, automationdom.ErrAPICallResetRefused
	}
	if err != nil {
		return nil, fmt.Errorf("api call repo: reset: %w", err)
	}
	return apiCallToEntity(&rec)
}

// Purge enforces the two retentions: whole rows past APICallRowRetention, and
// stored response bodies past their own (much shorter) expiry. The body sweep
// is what makes "opt-in, kept briefly" true rather than a comment.
func (r *AutomationAPICallRepository) Purge(ctx context.Context, now time.Time) (int, int, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM automation_api_calls WHERE created_at < $1`,
		now.Add(-automationdom.APICallRowRetention))
	if err != nil {
		return 0, 0, fmt.Errorf("api call repo: purge rows: %w", err)
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, 0, fmt.Errorf("api call repo: purge rows affected: %w", err)
	}
	res, err = r.db.ExecContext(ctx, `
		UPDATE automation_api_calls
		SET response_body = '', body_expires_at = NULL, updated_at = NOW()
		WHERE response_body <> '' AND body_expires_at IS NOT NULL AND body_expires_at < $1`, now)
	if err != nil {
		return int(deleted), 0, fmt.Errorf("api call repo: purge bodies: %w", err)
	}
	cleared, err := res.RowsAffected()
	if err != nil {
		return int(deleted), 0, fmt.Errorf("api call repo: purge bodies affected: %w", err)
	}
	return int(deleted), int(cleared), nil
}

// truncateAPICallError bounds what a callee's error text or an operator's note
// can occupy. An 1С gateway's 500 page is HTML, and storing megabytes of it in
// a column the journal renders is how the ledger itself becomes the leak. The
// cut is made on a rune boundary: a truncated Cyrillic message would otherwise
// end in half a character, which Postgres rejects for a UTF-8 text column.
func truncateAPICallError(s string) string {
	const maxLen = 512
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

var _ automationdom.APICallLedger = (*AutomationAPICallRepository)(nil)
