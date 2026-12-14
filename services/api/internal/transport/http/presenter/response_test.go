package presenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	domainauth "github.com/InterstormPRO/interstorm/services/api/internal/domain/auth"
	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/doc"
	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	roledom "github.com/InterstormPRO/interstorm/services/api/internal/domain/role"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/httpx"
)

func newTestRequest(requestID string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	if requestID != "" {
		r = r.WithContext(httpx.WithRequestID(r.Context(), requestID))
	}
	return r
}

func TestOK(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("req-1")

	OK(w, r, map[string]any{"x": 1})

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !env.Success {
		t.Fatal("expected success=true")
	}
	if env.RequestID != "req-1" {
		t.Fatalf("expected request_id req-1, got %q", env.RequestID)
	}
}

func TestCreated(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Created(w, r, map[string]any{"created": true})

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", w.Code)
	}
}

func TestError_DomainMapping(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, userdom.ErrNotFound)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.ErrorCode != string(apierr.CodeUserNotFound) {
		t.Fatalf("expected %q, got %q", apierr.CodeUserNotFound, env.ErrorCode)
	}
}

func TestError_APIErrorCodeMapping(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, apierr.New(apierr.CodeBadRequest, "bad request body"))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.ErrorCode != string(apierr.CodeBadRequest) {
		t.Fatalf("expected %q, got %q", apierr.CodeBadRequest, env.ErrorCode)
	}
	if env.Error != "bad request body" {
		t.Fatalf("expected message passthrough, got %q", env.Error)
	}
}

func TestError_DetailsIncludedForAPIErrorWithDetails(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, apierr.NewWithDetails(
		apierr.CodePluginIncompatibleHostVersion,
		"plugin requires a newer host",
		map[string]string{"required_version": "v0.11.2", "host_version": "v0.10.0"},
	))

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.ErrorDetails["required_version"] != "v0.11.2" {
		t.Fatalf("expected required_version detail %q, got %q", "v0.11.2", env.ErrorDetails["required_version"])
	}
	if env.ErrorDetails["host_version"] != "v0.10.0" {
		t.Fatalf("expected host_version detail %q, got %q", "v0.10.0", env.ErrorDetails["host_version"])
	}
}

func TestError_DetailsOmittedWhenNotSet(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, apierr.New(apierr.CodeBadRequest, "bad request body"))

	if strings := w.Body.String(); jsonHasKey(t, strings, "error_details") {
		t.Fatalf("expected error_details to be omitted, got body: %s", strings)
	}
}

func TestError_IssuesIncludedForPolicyErrors(t *testing.T) {
	w := httptest.NewRecorder()
	Error(w, newTestRequest(""), apierr.NewWithIssues(apierr.CodeRolePolicyInvalid, "the policy is not valid",
		[]apierr.Issue{{Path: "statements[0].actions[1]", Message: `unknown action "x:y"`}}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.ErrorCode != "ROLE_POLICY_INVALID" || len(env.Issues) != 1 || env.Issues[0].Path != "statements[0].actions[1]" {
		t.Fatalf("envelope = %+v", env)
	}
	// ... and omitted for every other error
	w = httptest.NewRecorder()
	Error(w, newTestRequest(""), apierr.New(apierr.CodeBadRequest, "x"))
	if jsonHasKey(t, w.Body.String(), "issues") {
		t.Fatalf("issues must be omitted when empty: %s", w.Body.String())
	}
}

func TestError_RoleDomainMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   apierr.Code
	}{
		{roledom.ErrNotFound, 404, apierr.CodeRoleNotFound},
		{roledom.ErrNameTaken, 409, apierr.CodeRoleNameTaken},
		{roledom.ErrNameInvalid, 400, apierr.CodeRoleNameInvalid},
		{roledom.ErrSystemRole, 409, apierr.CodeRoleIsSystem},
		{roledom.ErrIsDefault, 409, apierr.CodeRoleIsDefault},
		{roledom.ErrLastWildcard, 409, apierr.CodeRoleLastAdmin},
		{roledom.ErrNotAttachable, 422, apierr.CodeRoleNotAttachable},
		{fmt.Errorf("wrapped: %w", roledom.ErrNotAttachable), 422, apierr.CodeRoleNotAttachable},
		{roledom.ErrMemberNotFound, 404, apierr.CodeProjectMemberNotFound},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		Error(w, newTestRequest(""), tc.err)
		var env envelope
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if w.Code != tc.status || env.ErrorCode != string(tc.code) {
			t.Errorf("%v: %d %s, want %d %s", tc.err, w.Code, env.ErrorCode, tc.status, tc.code)
		}
		// the same code raised as an *apierr.Error maps to the same status
		w = httptest.NewRecorder()
		Error(w, newTestRequest(""), apierr.New(tc.code, "x"))
		if w.Code != tc.status {
			t.Errorf("apierr %s: status %d, want %d", tc.code, w.Code, tc.status)
		}
	}
}

// TestError_MailDomainMapping is the mail surface: what a screen branches on when a
// mailbox, a request or a letter fails. Three of these share 409 and only the code
// tells them apart — a person must re-enter a password, an administrator must switch
// sending back on, and the local encryption key is what changed — so a missing case
// here would answer all three with INTERNAL_ERROR and a scrubbed message. The
// kinded not-founds unwrap to ErrNotFound, so their order in the switch matters: a
// vanished request must not be reported as a vanished mailbox.
func TestError_MailDomainMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   apierr.Code
	}{
		{maildom.ErrMailboxNotFound, 404, apierr.CodeMailboxNotFound},
		{maildom.ErrThreadNotFound, 404, apierr.CodeMailThreadNotFound},
		{maildom.ErrMessageNotFound, 404, apierr.CodeMailMessageNotFound},
		{maildom.ErrNotFound, 404, apierr.CodeMailNotFound},
		{fmt.Errorf("load: %w", maildom.ErrThreadNotFound), 404, apierr.CodeMailThreadNotFound},
		{maildom.ErrEmailTaken, 409, apierr.CodeMailAddressTaken},
		{maildom.ErrCredentialUnreadable, 409, apierr.CodeMailEncryptionRequired},
		{maildom.ErrCredentialRejected, 409, apierr.CodeMailAuthFailed},
		{maildom.ErrMailboxRevoked, 409, apierr.CodeMailboxRevoked},
		{maildom.ErrBodyUnavailable, 409, apierr.CodeMailBodyUnavailable},
		{maildom.ErrOAuthNotConfigured, 409, apierr.CodeMailOAuthNotConfigured},
		{maildom.ErrOAuthStateInvalid, 400, apierr.CodeMailOAuthStateInvalid},
		{maildom.ErrMessageDuplicate, 409, apierr.CodeMailDuplicateMessage},
		{maildom.ErrSendRefused, 409, apierr.CodeMailSendRefused},
		{maildom.ErrSendFailed, 502, apierr.CodeMailSendFailed},
		{maildom.ErrProviderUnavailable, 503, apierr.CodeMailUnreachable},
		{maildom.ErrStatusInvalid, 400, apierr.CodeMailStatusInvalid},
		{maildom.ErrNotSendable, 400, apierr.CodeMailStatusInvalid},
		{maildom.ErrTriageTransitionInvalid, 400, apierr.CodeMailStatusInvalid},
		{maildom.ErrReasonInvalid, 400, apierr.CodeMailStatusInvalid},
		{maildom.ErrEmailInvalid, 400, apierr.CodeMailInvalid},
		{maildom.ErrHostRequired, 400, apierr.CodeMailInvalid},
		{maildom.ErrTextTooLong, 400, apierr.CodeMailInvalid},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		Error(w, newTestRequest(""), tc.err)
		var env envelope
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if w.Code != tc.status || env.ErrorCode != string(tc.code) {
			t.Errorf("%v: %d %s, want %d %s", tc.err, w.Code, env.ErrorCode, tc.status, tc.code)
		}
		// the same code raised as an *apierr.Error maps to the same status
		w = httptest.NewRecorder()
		Error(w, newTestRequest(""), apierr.New(tc.code, "x"))
		if w.Code != tc.status {
			t.Errorf("apierr %s: status %d, want %d", tc.code, w.Code, tc.status)
		}
	}
}

// ErrSubjectNormRequired is a thread written without the folded subject the matcher
// needs: a bug in this product rather than anything a caller can correct, so it keeps
// the default 500 instead of borrowing a code a screen would act on.
func TestError_MailProgrammingMistakeIsNotMapped(t *testing.T) {
	status, code := statusAndCodeFor(maildom.ErrSubjectNormRequired)
	if status != http.StatusInternalServerError || code != apierr.CodeInternalError {
		t.Fatalf("%d %s, want 500 INTERNAL_ERROR", status, code)
	}
}

func jsonHasKey(t *testing.T, body, key string) bool {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	_, ok := raw[key]
	return ok
}

func TestError_InternalMessageIsSanitized(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, errors.New("db exploded"))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}

	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.ErrorCode != string(apierr.CodeInternalError) {
		t.Fatalf("expected INTERNAL_ERROR, got %q", env.ErrorCode)
	}
	if env.Error != "internal server error" {
		t.Fatalf("expected sanitized internal message, got %q", env.Error)
	}
}

func TestStatusAndCodeFor_DomainAuthErrors(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantCode   apierr.Code
	}{
		{domainauth.ErrInvalidCredentials, http.StatusUnauthorized, apierr.CodeInvalidCredentials},
		{domainauth.ErrTokenInvalid, http.StatusUnauthorized, apierr.CodeTokenInvalid},
		{domainauth.ErrSessionInvalidated, http.StatusUnauthorized, apierr.CodeTokenInvalid},
	}

	for _, tc := range cases {
		status, code := statusAndCodeFor(tc.err)
		if status != tc.wantStatus || code != tc.wantCode {
			t.Fatalf("for %v expected (%d,%s), got (%d,%s)", tc.err, tc.wantStatus, tc.wantCode, status, code)
		}
	}
}

// The default of a kind (role, task status, task type) cannot be
// deleted; that is a conflict with the current state, so 409 with a code the
// UI can tell apart from "still in use".
func TestStatusAndCodeFor_DefaultCannotBeDeleted(t *testing.T) {
	cases := []struct {
		err      error
		wantCode apierr.Code
	}{
		{roledom.ErrIsDefault, apierr.CodeRoleIsDefault},
		{roledom.ErrNoDefault, apierr.CodeRoleNoDefault},
		{taskdom.ErrStatusIsDefault, apierr.CodeTaskStatusIsDefault},
		{taskdom.ErrTypeIsDefault, apierr.CodeTaskTypeIsDefault},
	}

	for _, tc := range cases {
		status, code := statusAndCodeFor(tc.err)
		if status != http.StatusConflict || code != tc.wantCode {
			t.Fatalf("for %v expected (409,%s), got (%d,%s)", tc.err, tc.wantCode, status, code)
		}
	}
}

// TestStatusAndCodeFor_ProviderCLIErrors locks in that every provider_cli
// validation error agentsvc.Service can return maps to a 400 Bad Request
// with its own error code — before this test existed, none of these six
// sentinels had a case in statusAndCodeFor's switch, so they silently fell
// through to the default (500 Internal Server Error, CodeInternalError,
// and a scrubbed "internal server error" message) for what are actually
// ordinary client input errors (an invalid cli_provider, a missing
// default_environment_id, etc.) — see Error's own sanitization branch for
// why that default is specifically the wrong outcome for a 4xx-shaped
// error: it hides the real message from the client and logs a false-positive
// slog.Error for every occurrence.
func TestStatusAndCodeFor_ProviderCLIErrors(t *testing.T) {
	cases := []struct {
		err      error
		wantCode apierr.Code
	}{
		{agentdom.ErrCLIProviderInvalid, apierr.CodeAgentCLIProviderInvalid},
		{agentdom.ErrCLIAuthModeInvalid, apierr.CodeAgentCLIAuthModeInvalid},
		{agentdom.ErrCLIProviderNoAPIKeyAuth, apierr.CodeAgentCLIProviderNoAPIKeyAuth},
		{agentdom.ErrDefaultEnvironmentRequiredForCLIProvider, apierr.CodeAgentDefaultEnvironmentRequiredForCLIProvider},
		{agentdom.ErrCLIProviderNotSupportedForGlobalAgents, apierr.CodeAgentCLIProviderNotSupportedForGlobalAgents},
		{agentdom.ErrAgentNotProviderCLI, apierr.CodeAgentNotProviderCLI},
	}

	for _, tc := range cases {
		status, code := statusAndCodeFor(tc.err)
		if status != http.StatusBadRequest || code != tc.wantCode {
			t.Errorf("for %v expected (400,%s), got (%d,%s)", tc.err, tc.wantCode, status, code)
		}
	}
}

// TestStatusAndCodeFor_RagModeInvalid is the same regression guard as
// TestStatusAndCodeFor_ProviderCLIErrors, for agentdom.ErrRagModeInvalid: an
// unvalidated value would surface as a 500 with a scrubbed message instead of
// the 400 the client can act on.
func TestStatusAndCodeFor_RagModeInvalid(t *testing.T) {
	status, code := statusAndCodeFor(agentdom.ErrRagModeInvalid)
	if status != http.StatusBadRequest || code != apierr.CodeAgentRagModeInvalid {
		t.Errorf("expected (400,%s), got (%d,%s)", apierr.CodeAgentRagModeInvalid, status, code)
	}
}

// TestStatusAndCodeFor_SkillNameInvalid is the same regression guard as
// TestStatusAndCodeFor_ProviderCLIErrors, for agentdom.ErrSkillNameInvalid
// (see validateSkillName's own doc comment on why an unmapped case here
// specifically matters: a 500 would also mean this rejection gets logged
// as an unhandled server error on every occurrence, not just a wrong
// status code).
func TestStatusAndCodeFor_SkillNameInvalid(t *testing.T) {
	status, code := statusAndCodeFor(agentdom.ErrSkillNameInvalid)
	if status != http.StatusBadRequest || code != apierr.CodeAgentSkillNameInvalid {
		t.Errorf("expected (400,%s), got (%d,%s)", apierr.CodeAgentSkillNameInvalid, status, code)
	}
}

func TestError_FieldNotSupportedForAgentType(t *testing.T) {
	w := httptest.NewRecorder()
	r := newTestRequest("")

	Error(w, r, fmt.Errorf("wrap: %w", &agentdom.FieldNotSupportedError{Fields: []string{"system_prompt", "git_committer_email"}}))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.ErrorCode != string(apierr.CodeAgentFieldNotSupportedForType) {
		t.Fatalf("expected %q, got %q", apierr.CodeAgentFieldNotSupportedForType, env.ErrorCode)
	}
	if env.ErrorDetails["fields"] != "system_prompt,git_committer_email" {
		t.Fatalf("unexpected fields detail: %q", env.ErrorDetails["fields"])
	}
}

func TestError_GitDetailBecomesProviderMessage(t *testing.T) {
	w := httptest.NewRecorder()
	Error(w, newTestRequest(""), gitdom.WithDetail(gitdom.ErrNotVisible, "token covers only acme/ui"))
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusConflict || env.ErrorCode != string(apierr.CodeGitRepositoryNotVisible) || env.Error != gitdom.ErrNotVisible.Error() ||
		env.ErrorDetails["provider_message"] != "token covers only acme/ui" {
		t.Fatalf("got %d %+v", w.Code, env)
	}
	w = httptest.NewRecorder()
	Error(w, newTestRequest(""), gitdom.ErrNotVisible)
	if jsonHasKey(t, w.Body.String(), "error_details") {
		t.Fatalf("no detail, no error_details: %s", w.Body)
	}
}

// A by-path write that keeps losing the race to another writer is a 409 the
// caller can retry, not a 500.
func TestStatusAndCodeFor_DocPathChanged(t *testing.T) {
	status, code := statusAndCodeFor(docdom.ErrDocPathChanged)
	if status != http.StatusConflict || code != apierr.CodeDocPathChanged {
		t.Errorf("expected (409,%s), got (%d,%s)", apierr.CodeDocPathChanged, status, code)
	}
}

// TestStatusAndCodeFor_HTTPSecretsAndJournal pins the codes the builder branches
// on. Two of them are load-bearing beyond a readable status:
// CodeAutomationCredentialInConfig is what makes the node panel offer "перенести
// в секрет", and it is only reachable because ErrValueInConfig is matched before
// the IsValidationError case that also claims it; CodeAPICallResetRefused tells
// an operator that the callee already answered, which no other code can.
func TestStatusAndCodeFor_HTTPSecretsAndJournal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   apierr.Code
	}{
		{"credential left in a node config", httpsecretdom.ErrValueInConfig, http.StatusBadRequest, apierr.CodeAutomationCredentialInConfig},
		{"a secret that is not this project's", httpsecretdom.ErrNotFound, http.StatusNotFound, apierr.CodeHTTPSecretNotFound},
		{"a taken label", httpsecretdom.ErrNameTaken, http.StatusConflict, apierr.CodeHTTPSecretNameTaken},
		{"ciphertext the current key cannot open", httpsecretdom.ErrValueUnreadable, http.StatusConflict, apierr.CodeHTTPSecretValueUnreadable},
		{"an empty label", fmt.Errorf("%w: x", httpsecretdom.ErrNameRequired), http.StatusBadRequest, apierr.CodeHTTPSecretInvalid},
		{"an empty value", httpsecretdom.ErrValueRequired, http.StatusBadRequest, apierr.CodeHTTPSecretInvalid},
		{"a journal row of another project", automationdom.ErrAPICallNotFound, http.StatusNotFound, apierr.CodeAPICallNotFound},
		{"a reset that would send twice", automationdom.ErrAPICallResetRefused, http.StatusConflict, apierr.CodeAPICallResetRefused},
	} {
		status, code := statusAndCodeFor(tc.err)
		if status != tc.wantStatus || code != tc.wantCode {
			t.Errorf("%s: expected (%d,%s), got (%d,%s)", tc.name, tc.wantStatus, tc.wantCode, status, code)
		}
	}
}
