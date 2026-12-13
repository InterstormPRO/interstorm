package worker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
)

// The tests here are for the governed send path both outbound blocks share:
// where a credential may come from, what the ledger was told, and what is
// allowed to reach a string an operator or a workflows:read viewer can see.
// The permission half of the design lives in the handlers and the router; the
// repository's SQL is covered by the pg suite.

// fakeSecretStore stands in for the http-secrets service. It records the ids it
// was asked for, because "the store was never consulted" is as much a guarantee
// as "the value arrived".
type fakeSecretStore struct {
	values map[uuid.UUID]string
	err    error
	asked  []uuid.UUID
}

func (f *fakeSecretStore) Resolve(_ context.Context, _ uuid.UUID, id uuid.UUID) (string, error) {
	f.asked = append(f.asked, id)
	if f.err != nil {
		return "", f.err
	}
	v, ok := f.values[id]
	if !ok {
		return "", httpsecretdom.ErrNotFound
	}
	return v, nil
}

// ledgerMark is one recorded outcome, so a test can assert which status the
// ledger was moved to and what body was attached to it.
type ledgerMark struct {
	callID uuid.UUID
	status int
	body   string
	err    string
	expiry *time.Time
}

// fakeAPICallLedger is the ledger under test: it hands out the outcome the test
// asks for and remembers every claim and every outcome it was told about.
type fakeAPICallLedger struct {
	outcome   automationdom.ClaimOutcome
	status    automationdom.APICallStatus
	claimErr  error
	markErr   error
	callID    uuid.UUID
	claims    []automationdom.APICallClaim
	sent      []ledgerMark
	failed    []ledgerMark
	unknown   []ledgerMark
	purgeRuns int
}

func newFakeLedger() *fakeAPICallLedger {
	return &fakeAPICallLedger{callID: uuid.New()}
}

func (f *fakeAPICallLedger) Claim(_ context.Context, in automationdom.APICallClaim) (*automationdom.ClaimResult, error) {
	f.claims = append(f.claims, in)
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	outcome := f.outcome
	if outcome == "" {
		outcome = automationdom.ClaimGranted
	}
	return &automationdom.ClaimResult{
		Outcome:  outcome,
		CallID:   f.callID,
		DedupKey: in.DedupKey,
		Status:   f.status,
	}, nil
}

func (f *fakeAPICallLedger) MarkSent(_ context.Context, id, _ uuid.UUID, statusCode int, body string, expiry *time.Time) error {
	f.sent = append(f.sent, ledgerMark{callID: id, status: statusCode, body: body, expiry: expiry})
	return f.markErr
}

func (f *fakeAPICallLedger) MarkFailed(_ context.Context, id, _ uuid.UUID, errText, body string, expiry *time.Time) error {
	f.failed = append(f.failed, ledgerMark{callID: id, body: body, err: errText, expiry: expiry})
	return f.markErr
}

func (f *fakeAPICallLedger) MarkUnknown(_ context.Context, id, _ uuid.UUID, errText, body string, expiry *time.Time) error {
	f.unknown = append(f.unknown, ledgerMark{callID: id, body: body, err: errText, expiry: expiry})
	return f.markErr
}

func (f *fakeAPICallLedger) GetCall(context.Context, uuid.UUID, uuid.UUID) (*automationdom.APICall, error) {
	return nil, automationdom.ErrAPICallNotFound
}

func (f *fakeAPICallLedger) ListCalls(context.Context, automationdom.APICallFilter) ([]*automationdom.APICall, error) {
	return nil, nil
}

func (f *fakeAPICallLedger) GetCallBody(context.Context, uuid.UUID, uuid.UUID) (string, *time.Time, error) {
	return "", nil, automationdom.ErrAPICallNotFound
}

func (f *fakeAPICallLedger) Reset(context.Context, uuid.UUID, uuid.UUID, string) (*automationdom.APICall, error) {
	return nil, automationdom.ErrAPICallNotFound
}

func (f *fakeAPICallLedger) Purge(context.Context, time.Time) (int, int, error) {
	f.purgeRuns++
	return 0, 0, nil
}

// sentRequest is the request as the callee saw it, captured for inspection.
type sentRequest struct {
	method     string
	requestURI string
	header     http.Header
	body       []byte
}

// sendHarness is one governed send: a consumer wired to a test server, an
// optional ledger and an optional secret store.
type sendHarness struct {
	t       *testing.T
	c       *AutomationConsumer
	ledger  *fakeAPICallLedger
	secrets *fakeSecretStore
	request *sentRequest
	server  *httptest.Server
}

func newSendHarness(t *testing.T, status int, respBody string) *sendHarness {
	t.Helper()
	rec := &sentRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := make([]byte, r.ContentLength)
		if r.ContentLength > 0 {
			_, _ = r.Body.Read(data)
		}
		rec.method = r.Method
		rec.requestURI = r.URL.RequestURI()
		rec.header = r.Header.Clone()
		rec.body = data
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)

	ledger := newFakeLedger()
	secrets := &fakeSecretStore{values: map[uuid.UUID]string{}}
	c := (&AutomationConsumer{log: discardLogger()}).
		WithHTTPClient(srv.Client()).
		WithAPICallLedger(ledger).
		WithHTTPSecrets(secrets)
	return &sendHarness{
		t:       t,
		c:       c,
		ledger:  ledger,
		secrets: secrets,
		request: rec,
		server:  srv,
	}
}

// send runs one governed request with defaults filled in.
func (h *sendHarness) send(policy automationdom.OutboundPolicy, url string, headers map[string]string, body string) (*outboundResult, error) {
	h.t.Helper()
	call := outboundCall{
		Kind:         automationdom.APICallKindCallAPI,
		Label:        "call_api",
		ProjectID:    uuid.New(),
		AutomationID: uuid.New(),
		NodeID:       uuid.New(),
		RunID:        uuid.New(),
		Policy:       policy,
		Method:       http.MethodPost,
		URL:          url,
		Headers:      headers,
		Body:         &body,
	}
	return h.c.sendOutbound(context.Background(), call)
}

func (h *sendHarness) sendPlain(url string) (*outboundResult, error) {
	h.t.Helper()
	return h.send(automationdom.OutboundPolicy{IdempotencyKey: "case-1"}, url, nil, `{"a":1}`)
}

// sent reports whether a request ever reached the test server. Most of these
// tests are about the cases where it must not.
func (h *sendHarness) sent() bool { return h.request.method != "" }

// --- secret references -------------------------------------------------------

func TestSendOutbound_ResolvesSecretRefsEverywhere(t *testing.T) {
	secretID := uuid.New()
	h := newSendHarness(t, http.StatusOK, `{"ok":true}`)
	h.secrets.values[secretID] = "tok_live_9f3a"

	_, err := h.send(
		automationdom.OutboundPolicy{IdempotencyKey: "case-1"},
		h.server.URL+"/pay?token=secret:"+secretID.String(),
		map[string]string{"Authorization": "Bearer secret:" + secretID.String()},
		`{"token":"secret:`+secretID.String()+`"}`,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := h.request.header.Get("Authorization"); got != "Bearer tok_live_9f3a" {
		t.Fatalf("header = %q, want the resolved value", got)
	}
	if got := h.request.body; !strings.Contains(string(got), "tok_live_9f3a") || strings.Contains(string(got), "secret:") {
		t.Fatalf("body = %s, want the resolved value and no leftover reference", got)
	}
	// The reference is substituted verbatim, before any escaping: the URL the
	// callee must receive carries the token, not its percent-encoded form.
	if got := h.request.requestURI; got != "/pay?token=tok_live_9f3a" {
		t.Fatalf("requestURI = %q, want the token sent exactly as stored", got)
	}
	if len(h.secrets.asked) == 0 {
		t.Fatal("expected the store to be consulted")
	}
}

func TestSendOutbound_UnresolvableSecretNeverReachesCallee(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")

	_, err := h.sendPlain(h.server.URL + "/pay?token=secret:" + uuid.NewString())
	if err == nil {
		t.Fatal("expected an unresolved reference to fail the step")
	}
	if h.sent() {
		t.Fatal("the literal secret:<id> must never be sent to a callee")
	}
	// The failure happens before the claim: a graph that cannot resolve its own
	// configuration must not consume the business key either.
	if len(h.ledger.claims) != 0 {
		t.Fatalf("expected no claim, got %d", len(h.ledger.claims))
	}
}

func TestSendOutbound_MissingSecretStoreFails(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	h.c.secrets = nil

	_, err := h.sendPlain(h.server.URL + "/pay?token=secret:" + uuid.NewString())
	if err == nil {
		t.Fatal("expected a deployment without the secret store to fail rather than send a reference")
	}
	if h.sent() {
		t.Fatal("no request may go out with an unresolved reference")
	}
}

// TestSendOutbound_VariableValueCannotReferenceASecret is the reason references
// are resolved before templates: a task title, a webhook payload or any other
// data that happens to contain someone's secret id must not be able to make this
// request carry that credential.
func TestSendOutbound_VariableValueCannotReferenceASecret(t *testing.T) {
	secretID := uuid.New()
	h := newSendHarness(t, http.StatusOK, "ok")
	h.secrets.values[secretID] = "tok_live_9f3a"

	body := `{"title":"{{task.title}}"}`
	call := outboundCall{
		Kind:         automationdom.APICallKindCallAPI,
		Label:        "call_api",
		ProjectID:    uuid.New(),
		AutomationID: uuid.New(),
		NodeID:       uuid.New(),
		RunID:        uuid.New(),
		Policy:       automationdom.OutboundPolicy{IdempotencyKey: "case-1"},
		Method:       http.MethodPost,
		URL:          h.server.URL + "/pay",
		Body:         &body,
		Vars:         map[string]string{"task.title": "secret:" + secretID.String()},
	}
	if _, err := h.c.sendOutbound(context.Background(), call); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(string(h.request.body), "tok_live_9f3a") {
		t.Fatalf("data smuggled a credential into the request: %s", h.request.body)
	}
	if !strings.Contains(string(h.request.body), "secret:"+secretID.String()) {
		t.Fatalf("expected the value to pass through as the inert text it is, got %s", h.request.body)
	}
	if len(h.secrets.asked) != 0 {
		t.Fatalf("expected the store never to be consulted for data, got %d calls", len(h.secrets.asked))
	}
}

// TestSendOutbound_EscapesVariableValuesButNotReferences is the asymmetry that
// makes both halves work at once: a task title containing '&' cannot add query
// parameters the author never wrote, while a token the author put in the query
// arrives exactly as the store holds it.
func TestSendOutbound_EscapesVariableValuesButNotReferences(t *testing.T) {
	secretID := uuid.New()
	h := newSendHarness(t, http.StatusOK, "ok")
	h.secrets.values[secretID] = "tok&a=b"

	body := ""
	call := outboundCall{
		Kind: automationdom.APICallKindCallAPI, Label: "call_api",
		ProjectID: uuid.New(), AutomationID: uuid.New(), NodeID: uuid.New(),
		RunID: uuid.New(), Policy: automationdom.OutboundPolicy{IdempotencyKey: "case-1"},
		Method: http.MethodPost, URL: h.server.URL + "/pay?title={{task.title}}&token=secret:" + secretID.String(),
		Body: &body,
		Vars: map[string]string{"task.title": "A&B=nope"},
	}
	if _, err := h.c.sendOutbound(context.Background(), call); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	query := h.request.requestURI
	if !strings.Contains(query, "title=A%26B%3Dnope") {
		t.Fatalf("the variable value was not escaped for the query: %q", query)
	}
	if !strings.Contains(query, "token=tok&a=b") {
		t.Fatalf("the configured token must be sent verbatim: %q", query)
	}
}

// --- ledger outcomes ---------------------------------------------------------

func TestSendOutbound_DuplicateIsSuppressedAndNotSent(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	h.ledger.outcome = automationdom.ClaimDuplicate
	h.ledger.status = automationdom.APICallSent

	res, err := h.sendPlain(h.server.URL + "/pay")
	if err != nil {
		t.Fatalf("a suppressed duplicate is not a failure: %v", err)
	}
	if !res.Suppressed {
		t.Fatalf("res = %+v, want Suppressed", res)
	}
	if h.sent() {
		t.Fatal("the second run of the same business key must not reach the callee")
	}
	if !strings.Contains(res.Reason, "case-1") {
		t.Fatalf("reason = %q, want the key it collided with", res.Reason)
	}
}

func TestSendOutbound_BlockedClaimNamesTheRowToReset(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	h.ledger.outcome = automationdom.ClaimBlocked
	h.ledger.status = automationdom.APICallUnknown

	_, err := h.sendPlain(h.server.URL + "/pay")
	if err == nil {
		t.Fatal("an unknown outcome must stop the send")
	}
	if h.sent() {
		t.Fatal("a blocked call may duplicate an effect the callee already applied")
	}
	if !strings.Contains(err.Error(), h.ledger.callID.String()) {
		t.Fatalf("err = %v, want the journal row an operator has to reset", err)
	}
}

func TestSendOutbound_LedgerFailureStopsTheSend(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	h.ledger.claimErr = errors.New("boom")

	_, err := h.sendPlain(h.server.URL + "/pay")
	if err == nil {
		t.Fatal("expected the call to be withheld when the guard is unavailable")
	}
	if h.sent() {
		t.Fatal("not being able to check is not a licence to send a payment twice")
	}
}

func TestSendOutbound_SuccessStoresBodyOnlyWhenOptedIn(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, `{"receipt":"R-77"}`)
	if _, err := h.sendPlain(h.server.URL + "/pay"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(h.ledger.sent) != 1 {
		t.Fatalf("sent = %+v, want one mark", h.ledger.sent)
	}
	if h.ledger.sent[0].body != "" || h.ledger.sent[0].expiry != nil {
		t.Fatalf("a node that did not ask to keep the answer must not have one stored: %+v", h.ledger.sent[0])
	}
	if h.ledger.sent[0].status != http.StatusOK {
		t.Fatalf("status = %d", h.ledger.sent[0].status)
	}

	h2 := newSendHarness(t, http.StatusOK, `{"receipt":"R-77"}`)
	if _, err := h2.send(automationdom.OutboundPolicy{IdempotencyKey: "case-1", SaveResponse: true}, h2.server.URL+"/pay", nil, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(h2.ledger.sent) != 1 || h2.ledger.sent[0].body != `{"receipt":"R-77"}` {
		t.Fatalf("sent = %+v, want the opted-in body", h2.ledger.sent)
	}
	if h2.ledger.sent[0].expiry == nil || time.Until(*h2.ledger.sent[0].expiry) <= 0 {
		t.Fatal("an opted-in body must carry its own expiry")
	}
}

// TestSendOutbound_SaveResponseTruncatesBody is the ledger half of the cap the
// run-step half is tested in automation_consumer_test.go.
func TestSendOutbound_SaveResponseTruncatesBody(t *testing.T) {
	long := strings.Repeat("д", maxCallAPIResponseBody+500)
	h := newSendHarness(t, http.StatusOK, long)

	if _, err := h.send(automationdom.OutboundPolicy{IdempotencyKey: "case-1", SaveResponse: true}, h.server.URL+"/pay", nil, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := h.ledger.sent[0].body
	if !strings.HasSuffix(body, "(truncated)") {
		t.Fatalf("expected a truncated body, got %d bytes", len(body))
	}
	if !utf8.ValidString(body) {
		t.Fatal("truncating mid-rune yields bytes Postgres rejects as UTF-8 text")
	}
	if len(body) >= len(long) {
		t.Fatalf("stored body is %d bytes, want it shorter than the original %d", len(body), len(long))
	}
}

// TestSendOutbound_RefusalKeepsTheBodyForDebugging is why a failure stores the
// answer regardless of the opt-in: nobody can debug a 422 from an ЭДО gateway
// without it, and the row is readable only with the connector permission.
func TestSendOutbound_RefusalKeepsTheBodyForDebugging(t *testing.T) {
	h := newSendHarness(t, http.StatusUnprocessableEntity, `{"error":"no such payment"}`)

	_, err := h.sendPlain(h.server.URL + "/pay")
	if err == nil {
		t.Fatal("expected a 4xx to fail the step")
	}
	if len(h.ledger.failed) != 1 {
		t.Fatalf("failed = %+v, want one mark on the retryable path", h.ledger.failed)
	}
	if len(h.ledger.unknown) != 0 {
		t.Fatalf("a definitive refusal must not hold the key: %+v", h.ledger.unknown)
	}
	if !strings.Contains(h.ledger.failed[0].body, "no such payment") {
		t.Fatalf("stored body = %q", h.ledger.failed[0].body)
	}
	// And the operator's error text still has none of it.
	if strings.Contains(err.Error(), "no such payment") {
		t.Fatalf("the callee's body leaked into the step error: %v", err)
	}
	if !strings.Contains(err.Error(), h.ledger.callID.String()) {
		t.Fatalf("err = %v, want the journal row that does hold the body", err)
	}
}

func TestSendOutbound_ServerErrorHoldsTheKey(t *testing.T) {
	h := newSendHarness(t, http.StatusInternalServerError, `<!doctype html><h1>500</h1>`)

	if _, err := h.sendPlain(h.server.URL + "/pay"); err == nil {
		t.Fatal("expected a 5xx to fail the step")
	}
	if len(h.ledger.unknown) != 1 {
		t.Fatalf("unknown = %+v, want one held row", h.ledger.unknown)
	}
	if len(h.ledger.failed) != 0 {
		t.Fatalf("a 5xx says nothing about whether the callee acted: %+v", h.ledger.failed)
	}
	// The 500 page is exactly what an operator reads before deciding to reset.
	if !strings.Contains(h.ledger.unknown[0].body, "500") {
		t.Fatalf("held row kept no body: %+v", h.ledger.unknown[0])
	}
}

func TestSendOutbound_TransportErrorCarriesNoURL(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	secretID := uuid.New()
	h.secrets.values[secretID] = "tok_live_9f3a"

	// Close the server so the dial fails, and put the credential in the query:
	// net/http's *url.Error quotes the whole address, which is what used to land
	// in RunStep.error, in the WARN log and in the journal.
	target := h.server.URL + "/pay?token=secret:" + secretID.String()
	h.server.Close()

	_, err := h.sendPlain(target)
	if err == nil {
		t.Fatal("expected a transport failure")
	}
	text := err.Error()
	if strings.Contains(text, "tok_live_9f3a") {
		t.Fatalf("the plaintext credential reached the error text: %s", text)
	}
	if strings.Contains(text, "?token=") {
		t.Fatalf("the query string reached the error text: %s", text)
	}
	if len(h.ledger.unknown)+len(h.ledger.failed) != 1 {
		t.Fatalf("the ledger was told nothing: unknown=%+v failed=%+v", h.ledger.unknown, h.ledger.failed)
	}
	for _, mark := range append(h.ledger.unknown, h.ledger.failed...) {
		if strings.Contains(mark.err, "tok_live_9f3a") || strings.Contains(mark.err, "?token=") {
			t.Fatalf("the stored error carries the request's query: %q", mark.err)
		}
	}
}

// --- the business key --------------------------------------------------------

func TestDedupKeyFallsBackToTheRun(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")

	call := outboundCall{
		Kind: automationdom.APICallKindCallAPI, Label: "call_api",
		ProjectID: uuid.New(), AutomationID: uuid.New(), NodeID: uuid.New(),
		RunID: uuid.New(), Method: http.MethodGet, URL: h.server.URL + "/pay",
	}
	key, err := h.c.dedupKey(context.Background(), call)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if key != "run:"+call.RunID.String() {
		t.Fatalf("key = %q, want the run fallback", key)
	}
}

func TestDedupKeyRendersVariables(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	call := outboundCall{
		Kind: automationdom.APICallKindCallAPI, Label: "call_api",
		ProjectID: uuid.New(), AutomationID: uuid.New(), NodeID: uuid.New(),
		RunID: uuid.New(), Method: http.MethodGet, URL: h.server.URL + "/pay",
		Policy: automationdom.OutboundPolicy{IdempotencyKey: "pay-{{task.custom_field.order_no}}"},
		Vars:   map[string]string{"task.custom_field.order_no": "ЗАК-1005"},
	}
	key, err := h.c.dedupKey(context.Background(), call)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if key != "pay-ЗАК-1005" {
		t.Fatalf("key = %q", key)
	}
}

func TestDedupKeyRefusesASecretReference(t *testing.T) {
	secretID := uuid.New()
	h := newSendHarness(t, http.StatusOK, "ok")
	h.secrets.values[secretID] = "tok_live_9f3a"

	_, err := h.send(automationdom.OutboundPolicy{IdempotencyKey: "pay-secret:" + secretID.String()}, h.server.URL+"/pay", nil, "")
	if err == nil {
		t.Fatal("expected a key that references a secret to be refused")
	}
	if h.sent() {
		t.Fatal("nothing may be sent once the key is refused")
	}
	if len(h.ledger.claims) != 0 {
		t.Fatal("a refused key must not create a row")
	}
}

func TestDedupKeyRefusesAnOverlongKey(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")

	_, err := h.send(automationdom.OutboundPolicy{IdempotencyKey: strings.Repeat("k", automationdom.MaxDedupKeyLength+1)}, h.server.URL+"/pay", nil, "")
	if err == nil {
		t.Fatal("expected an over-long key to be refused")
	}
	if h.sent() || len(h.ledger.claims) != 0 {
		t.Fatal("nothing may be sent or claimed once the key is refused")
	}
}

// TestSendOutbound_JournalRowHasNoQuery is the shape the ledger is written with:
// host and path, never the query a token may be sitting in.
func TestSendOutbound_JournalRowHasNoQuery(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")

	if _, err := h.send(automationdom.OutboundPolicy{IdempotencyKey: "case-1"}, h.server.URL+"/pay?token=tok_live_9f3a", nil, ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	claim := h.ledger.claims[0]
	if strings.Contains(claim.Path, "?") || strings.Contains(claim.Path, "tok_live_9f3a") {
		t.Fatalf("path = %q, want no query string", claim.Path)
	}
	if claim.Host == "" {
		t.Fatalf("host = %q, want the callee's address so the journal is usable", claim.Host)
	}
}

// TestSendOutbound_LedgerWriteFailureDoesNotChangeTheOutcome is the degradation
// rule: a row that cannot be updated must not turn a call the callee accepted
// into a failed one.
func TestSendOutbound_LedgerWriteFailureDoesNotChangeTheOutcome(t *testing.T) {
	h := newSendHarness(t, http.StatusOK, "ok")
	h.ledger.markErr = errors.New("db down")

	res, err := h.sendPlain(h.server.URL + "/pay")
	if err != nil {
		t.Fatalf("a ledger write failure must not fail a sent call: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("res = %+v", res)
	}
}

// --- pure helpers ------------------------------------------------------------

func TestRedactLocationDropsTheQuery(t *testing.T) {
	host, path := redactLocation("https://edo.example.ru/pay/token?sig=abc")
	if host != "edo.example.ru" || path != "/pay/token" {
		t.Fatalf("got %q %q", host, path)
	}
	if h, p := redactLocation("://not a url"); h != "" || p != "" {
		t.Fatalf("an unparsable url must yield nothing, got %q %q", h, p)
	}
}

func TestTruncateBodyCutsOnARuneBoundary(t *testing.T) {
	cutAt := maxCallAPIResponseBody - 1
	body := strings.Repeat("a", cutAt) + "я" + strings.Repeat("b", 100)

	got := truncateBody(body)
	if !utf8.ValidString(got) {
		t.Fatal("truncation split a multi-byte rune")
	}
	if !strings.HasSuffix(got, "…(truncated)") {
		t.Fatalf("got %q", got)
	}
	if len(got) >= len(body) {
		t.Fatalf("got %d bytes, want fewer than the original %d", len(got), len(body))
	}
	if same := truncateBody("short"); same != "short" {
		t.Fatalf("a short body must come back untouched, got %q", same)
	}
}

func TestSanitizeTransportErrorDropsTheURL(t *testing.T) {
	inner := errors.New("dial tcp: lookup edo.example.ru: no such host")
	err := sanitizeTransportError(&url.Error{Op: "Get", URL: "https://edo.example.ru/pay?token=tok_live_9f3a", Err: inner})

	if strings.Contains(err.Error(), "https://") || strings.Contains(err.Error(), "tok_live_9f3a") {
		t.Fatalf("got %q, want no trace of the request address", err)
	}
	if !strings.Contains(err.Error(), "Get") || !strings.Contains(err.Error(), "no such host") {
		t.Fatalf("got %q, want the operation and the reason", err)
	}
}

var _ automationdom.APICallLedger = (*fakeAPICallLedger)(nil)
var _ automationSecretResolver = (*fakeSecretStore)(nil)
