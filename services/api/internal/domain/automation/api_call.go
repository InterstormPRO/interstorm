package automationdom

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Ledger errors. They join errors.go's sentinels, but live here because the
// journal screen maps them separately from the graph's own failures.
var (
	// ErrAPICallNotFound is returned for a journal row that does not exist in
	// the caller's project — the same answer for "not yours", so the journal
	// cannot be used to probe other projects for row ids.
	ErrAPICallNotFound = errors.New("automation: api call record not found")
	// ErrAPICallResetRefused guards the one reset that would be harmful: a
	// 'sent' row reset to claimable lets the next run send the same call
	// twice, which is precisely what the ledger exists to prevent.
	ErrAPICallResetRefused = errors.New("automation: this call was sent and cannot be reset")
)

// This file is the ledger behind the two outbound blocks (call_api and
// docauto_send_document): one automation_api_calls row per (node, business key).
//
// It exists because the engine's deduplication stops at the run boundary.
// Within a run a node never fires twice — walk seeds its visited map from the
// run's recorded steps and a resumed walk does the same — but the trigger
// stream is delivered at-least-once and several consumer exit paths leave a
// message unacknowledged, so processPending replays it and a whole NEW run of
// the same graph executes. New run_id, same payment request, sent twice. The
// only identity that survives that is the one the node's author declares, so
// the row is keyed on it and the run id is merely the claim token.
//
// See migrations/000122_automation_api_calls.sql for the schema and
// migrations/000121_http_secret_values.sql for where the credentials moved to.

// APICallKind labels which block wrote the row, so the journal can name it
// without re-reading the node's config.
type APICallKind string

const (
	APICallKindCallAPI     APICallKind = "call_api"
	APICallKindDocautoSend APICallKind = "docauto_send"
)

// APICallStatus is automation_api_calls.status: what is honestly known about
// the call, not what the block would like to believe.
type APICallStatus string

const (
	// APICallPending means a run holds the claim and has not reported an
	// outcome. A row stuck here is abandoned, and the claim window decides
	// whether the next run may take it over.
	APICallPending APICallStatus = "pending"
	// APICallSent means the callee answered 2xx. It suppresses repeats.
	APICallSent APICallStatus = "sent"
	// APICallFailed means the call definitively did not happen — the request
	// was rejected before it left, or the callee answered a non-2xx status to
	// an idempotent-intent request. The next run may retry it immediately.
	APICallFailed APICallStatus = "failed"
	// APICallUnknown means the request was handed to the transport and the
	// outcome is not knowable from here (connection dropped, timeout). The
	// callee may have applied it. No run may retry it automatically; a human
	// resets the row once they have checked, which is the entire reason the
	// ledger distinguishes this from failed.
	APICallUnknown APICallStatus = "unknown"
)

// The windows the ledger runs on. They are constants rather than node config
// because an author choosing a dedup window is choosing when a duplicate
// payment may go out, and every reasonable choice is the same one: long enough
// to cover a stream replay and a manual re-run of the same case, short enough
// that a stuck row cannot hold a workflow hostage forever.
const (
	// APICallClaimWindow is how long a granted claim suppresses a repeat of
	// the same business key. Replays from the trigger stream arrive within
	// seconds or minutes; an hour covers the worst backlog and stays well
	// inside a workday, so a legitimately repeated call (the same task, next
	// week) is not blocked.
	APICallClaimWindow = time.Hour
	// APICallUnknownHold is how long an 'unknown' row blocks the key without
	// a human resetting it. Longer than the claim window on purpose: the
	// operator should decide, and if nobody does, the workflow unblocks
	// itself eventually rather than being dead permanently.
	APICallUnknownHold = 24 * time.Hour
	// APICallRowRetention is how far back the journal reaches. Rows are
	// deleted past it by the retention sweep — the ledger's job is the window
	// above, not archiving.
	APICallRowRetention = 30 * 24 * time.Hour
	// APICallBodyRetention bounds how long an opt-in response-body copy is
	// kept. Much shorter than the row's: metadata is harmless, a МИС answer
	// body is personal data.
	APICallBodyRetention = 24 * time.Hour
	// MaxDedupKeyLength bounds a rendered business key. Keys are task ids,
	// order numbers and the like; the cap exists so a template that expands
	// to a whole document cannot become a unique-index entry.
	MaxDedupKeyLength = 512
)

// APICall is one automation_api_calls row.
type APICall struct {
	ID           uuid.UUID
	ProjectID    uuid.UUID
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	Kind         APICallKind
	DedupKey     string
	// RunID is the last run that touched the row, kept so the journal can
	// answer "what did this run send". Not a lock: the claim window is that.
	RunID  *uuid.UUID
	Status APICallStatus
	// Attempts counts claims, so the journal can show "sent on the 3rd try".
	Attempts int
	// Duplicates counts the runs this row suppressed. It is a counter on the
	// winning row rather than its own rows because (node_id, dedup_key) is
	// unique: a suppressed call must never overwrite the record of the call
	// that actually went out.
	Duplicates int
	// Method/Host/Path describe the request without its query string: a token
	// in a query parameter is a legitimate configuration, so the full URL must
	// not be reproduced in a table the journal reads.
	Method string
	Host   string
	Path   string
	// ResponseStatus is nil until the callee answered.
	ResponseStatus *int
	// ResponseBody is stored only when the node opted in
	// (ActionConfig.SaveResponse) and only until BodyExpiresAt. Empty means
	// "not stored", which is why the journal reads it through a separate,
	// narrower permission than the metadata.
	ResponseBody  string
	LastError     string
	ExpiresAt     time.Time
	BodyExpiresAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// HasBody is computed by the read (response_body <> '' AND not yet
	// expired), because the reads that fill this struct deliberately do not
	// select the body itself. The journal uses it to decide whether to offer
	// the body at all.
	HasBody bool
}

// APICallClaim is one attempt to take the (node, key) row.
type APICallClaim struct {
	// ID is generated by the caller so the granted path can reference the row
	// before the insert returns it.
	ID           uuid.UUID
	ProjectID    uuid.UUID
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	Kind         APICallKind
	DedupKey     string
	RunID        uuid.UUID
	Method       string
	Host         string
	Path         string
	// ExpiresAt is the end of the suppression window; APICallLedger.Claim
	// extends it to the unknown hold when it has to take over an 'unknown'
	// row, which the caller never does.
	ExpiresAt time.Time
}

// ClaimOutcome is what the ledger decided about a claim.
type ClaimOutcome string

const (
	// ClaimGranted: the caller owns the key and must make the call.
	ClaimGranted ClaimOutcome = "granted"
	// ClaimDuplicate: the call already went out for this key inside the
	// window. The caller skips the request, reports the step as skipped, and
	// walks on — the graph is not stopped by a suppressed duplicate.
	ClaimDuplicate ClaimOutcome = "duplicate"
	// ClaimBlocked: the last attempt's outcome is unknown, so repeating it
	// could duplicate the effect. The caller fails the step with the row id
	// in the message so an operator can reset it from the journal.
	ClaimBlocked ClaimOutcome = "blocked"
)

// ClaimResult reports the ledger's decision.
type ClaimResult struct {
	Outcome ClaimOutcome
	// CallID is the row involved either way: the newly claimed one, or the
	// existing one that won.
	CallID uuid.UUID
	// DedupKey is the key that was claimed, echoed so a refused claim can name
	// the business case in the run step the operator reads.
	DedupKey string
	// Status is the stored status when the claim was not granted.
	Status APICallStatus
	// Attempts is the row's attempt counter after this claim.
	Attempts int
}

// APICallFilter narrows a journal read. Zero fields are unfiltered.
type APICallFilter struct {
	ProjectID    uuid.UUID
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	RunID        uuid.UUID
	Status       APICallStatus
	Kind         APICallKind
	Limit        int
	Offset       int
}

// APICallLedger is the persistence port for automation_api_calls. Like the
// drive ledger it is its own interface rather than a part of Repository, so
// the fakes that automation tests build do not have to grow methods they never
// reach, and so the worker can run with a nil ledger (every call then goes out
// ungoverned, which is today's behavior and the safe degradation).
type APICallLedger interface {
	// Claim takes the row for (NodeID, DedupKey): inserting it when new,
	// retaking a failed or expired one, and reporting duplicate or blocked
	// otherwise. One statement, so two replicas replaying the same message
	// cannot both be granted.
	Claim(ctx context.Context, in APICallClaim) (*ClaimResult, error)
	// MarkSent records the answer. responseBody is written only when the node
	// opted in; bodyExpiresAt bounds it. runID stays on the row for the
	// journal.
	MarkSent(ctx context.Context, id uuid.UUID, runID uuid.UUID, statusCode int, responseBody string, bodyExpiresAt *time.Time) error
	// MarkFailed releases the key for an immediate retry.
	//
	// A refused call always keeps the callee's answer, unlike a successful one
	// where the copy is opt-in: a 422 from an ЭДО gateway cannot be debugged
	// without its body, and whoever debugs a refusal is exactly the reader the
	// journal exists for. The copy is still bounded by bodyExpiresAt and still
	// only readable through the connector permission, so nothing about a
	// failure reaches workflows:read.
	MarkFailed(ctx context.Context, id uuid.UUID, runID uuid.UUID, errText string, responseBody string, bodyExpiresAt *time.Time) error
	// MarkUnknown holds the key for APICallUnknownHold. The answer is usually
	// absent here (the transport died), but a 5xx page is the one thing an
	// operator needs before deciding whether to reset the row, so it is stored
	// whenever there is one.
	MarkUnknown(ctx context.Context, id uuid.UUID, runID uuid.UUID, errText string, responseBody string, bodyExpiresAt *time.Time) error
	// GetCall reads one row of a project.
	GetCall(ctx context.Context, projectID, id uuid.UUID) (*APICall, error)
	// ListCalls reads the journal, newest first. It never returns
	// response_body: that column has its own read path with a narrower
	// permission.
	ListCalls(ctx context.Context, f APICallFilter) ([]*APICall, error)
	// GetCallBody reads one row's stored response body. Separate from
	// GetCall so the handler cannot leak it through the metadata path.
	GetCallBody(ctx context.Context, projectID, id uuid.UUID) (string, *time.Time, error)
	// Reset moves an 'unknown' or 'failed' row back to claimable, recording
	// who did it and why in last_error. It refuses a 'sent' row: resetting a
	// completed call would let the next run send it twice.
	Reset(ctx context.Context, projectID, id uuid.UUID, reason string) (*APICall, error)
	// Purge deletes rows older than the retention window and clears response
	// bodies past their own expiry, reporting (rows deleted, bodies cleared).
	Purge(ctx context.Context, now time.Time) (int, int, error)
}
