package dto

import (
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// APICallResponse is one row of the outbound-call journal.
//
// There is no response_body field: the answer a callee returned is read through
// its own endpoint under the connector permission, while everything here is
// readable with workflows:read. HasBody is what lets the journal screen offer
// the body without a second round trip and without showing an empty one.
type APICallResponse struct {
	ID           uuid.UUID  `json:"id"`
	AutomationID uuid.UUID  `json:"automation_id"`
	NodeID       uuid.UUID  `json:"node_id"`
	Kind         string     `json:"kind"`
	DedupKey     string     `json:"dedup_key"`
	RunID        *uuid.UUID `json:"run_id"`
	Status       string     `json:"status"`
	// Attempts is how many runs claimed the row, Duplicates how many were
	// suppressed — the two numbers that show the guard doing its job.
	Attempts   int    `json:"attempts"`
	Duplicates int    `json:"duplicates"`
	Method     string `json:"method"`
	// Host and Path are the request's location without its query string: a
	// token configured into a URL must not reappear in a table that
	// workflows:read can list.
	Host string `json:"host"`
	Path string `json:"path"`
	// ResponseStatus is nil while the call has not been answered.
	ResponseStatus *int `json:"response_status"`
	// LastError is why the attempt failed or stayed unknown, never the callee's
	// body.
	LastError     string     `json:"last_error"`
	ExpiresAt     time.Time  `json:"expires_at"`
	BodyExpiresAt *time.Time `json:"body_expires_at"`
	HasBody       bool       `json:"has_body"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// APICallsResponse is the journal list.
type APICallsResponse struct {
	Items []APICallResponse `json:"items"`
}

// APICallBodyResponse is one row's stored answer, the only shape that carries it.
type APICallBodyResponse struct {
	ID uuid.UUID `json:"id"`
	// ResponseBody is empty when the node never opted in or the copy already
	// aged out; BodyExpiresAt says which of the two the operator is looking at.
	ResponseBody  string     `json:"response_body"`
	BodyExpiresAt *time.Time `json:"body_expires_at"`
}

// ResetAPICallRequest is the body of POST .../api-calls/{callId}/reset. A blank
// Reason is allowed: the row then reads "reset by <account>", which is still more
// than a journal with no attribution.
type ResetAPICallRequest struct {
	Reason string `json:"reason"`
}

// NewAPICallResponse maps one journal row.
func NewAPICallResponse(c *automationdom.APICall) APICallResponse {
	return APICallResponse{
		ID:             c.ID,
		AutomationID:   c.AutomationID,
		NodeID:         c.NodeID,
		Kind:           string(c.Kind),
		DedupKey:       c.DedupKey,
		RunID:          c.RunID,
		Status:         string(c.Status),
		Attempts:       c.Attempts,
		Duplicates:     c.Duplicates,
		Method:         c.Method,
		Host:           c.Host,
		Path:           c.Path,
		ResponseStatus: c.ResponseStatus,
		LastError:      c.LastError,
		ExpiresAt:      c.ExpiresAt,
		BodyExpiresAt:  c.BodyExpiresAt,
		HasBody:        c.HasBody,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

// NewAPICallsResponse maps a journal list.
func NewAPICallsResponse(calls []*automationdom.APICall) []APICallResponse {
	out := make([]APICallResponse, 0, len(calls))
	for _, c := range calls {
		out = append(out, NewAPICallResponse(c))
	}
	return out
}
