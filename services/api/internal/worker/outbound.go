package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	"github.com/InterstormPRO/interstorm/services/api/internal/pkg/vartemplate"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// automationSecretResolver is the outbound blocks' view of the secret store: one
// method, so a graph whose node references a secret fails clearly when the store
// is not wired instead of sending the reference string as a token.
type automationSecretResolver interface {
	Resolve(ctx context.Context, projectID, id uuid.UUID) (string, error)
}

// WithHTTPSecrets attaches the store the outbound blocks resolve secret:
// references against. Without it a reference is a hard failure — the literal
// "secret:<id>" must never reach a callee.
func (c *AutomationConsumer) WithHTTPSecrets(resolver automationSecretResolver) *AutomationConsumer {
	c.secrets = resolver
	return c
}

// WithAPICallLedger attaches the repeat guard and journal for call_api and
// docauto_send_document. Without it both blocks send ungoverned, which is
// exactly today's behavior and what a deployment without migration 000122 gets.
func (c *AutomationConsumer) WithAPICallLedger(ledger automationdom.APICallLedger) *AutomationConsumer {
	c.apiCalls = ledger
	return c
}

// refScanWindow is the length of a canonical UUID string, which is what a
// reference is made of after the prefix.
const refScanWindow = 36

// resolveSecretRefs replaces every secret:<uuid> reference in a config string
// with the plaintext value the store holds for it.
//
// It runs BEFORE the {{variable}} render on purpose, twice over. A reference
// that survives to the wire would be a broken integration, so an unresolvable
// one is an error rather than a pass-through. And resolving first means a
// reference can only ever come from the node's own configuration: a task title
// or a webhook payload that happens to contain "secret:<someone's id>" cannot
// make the engine attach that credential to a request the author never intended.
func (c *AutomationConsumer) resolveSecretRefs(ctx context.Context, projectID uuid.UUID, raw string) (string, error) {
	if !strings.Contains(raw, httpsecretdom.RefPrefix) {
		return raw, nil
	}
	var out strings.Builder
	// done is how far raw has been copied; the loop only ever scans forward in
	// raw, which is what makes a resolved value data rather than input.
	for done := 0; ; {
		at := strings.Index(raw[done:], httpsecretdom.RefPrefix)
		if at < 0 {
			out.WriteString(raw[done:])
			return out.String(), nil
		}
		start := done + at
		out.WriteString(raw[done:start])
		body := raw[start+len(httpsecretdom.RefPrefix):]
		if len(body) < refScanWindow {
			return "", fmt.Errorf("secret reference is incomplete")
		}
		id, err := uuid.Parse(body[:refScanWindow])
		if err != nil {
			return "", fmt.Errorf("secret reference %q is not a secret id",
				httpsecretdom.RefPrefix+body[:refScanWindow])
		}
		if c.secrets == nil {
			return "", fmt.Errorf("secret store is not configured on this deployment")
		}
		value, err := c.secrets.Resolve(ctx, projectID, id)
		if err != nil {
			return "", fmt.Errorf("resolve secret: %w", err)
		}
		out.WriteString(value)
		done = start + len(httpsecretdom.RefPrefix) + refScanWindow
	}
}

// renderOutboundText applies one config string of an outbound block: first the
// secret references, then the variable templates, with the escaper the field
// needs. The order is the security property described on resolveSecretRefs, so
// every caller of it gets the same guarantee — which is why the two outbound
// blocks share this instead of each rendering its own fields.
func (c *AutomationConsumer) renderOutboundText(ctx context.Context, projectID uuid.UUID, raw string, vars map[string]string, escape func(string) string) (string, error) {
	resolved, err := c.resolveSecretRefs(ctx, projectID, raw)
	if err != nil {
		return "", err
	}
	if escape == nil {
		return vartemplate.Render(resolved, vars), nil
	}
	return vartemplate.RenderEscaped(resolved, vars, escape), nil
}

// outboundCall is one governed request: everything the two outbound blocks know
// about what they want to send, before any secret or template is applied.
type outboundCall struct {
	// Kind and NodeID identify the ledger row; NodeID also carries the
	// block's identity in the journal.
	Kind         automationdom.APICallKind
	Label        string // the block's name, for error prefixes
	ProjectID    uuid.UUID
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	RunID        uuid.UUID
	Policy       automationdom.OutboundPolicy

	Method  string
	URL     string            // template, may hold secret references
	Headers map[string]string // values are templates
	// Body is the payload template for a text body; nil uses RawBody.
	Body *string
	// BodyJSON escapes substituted values for a JSON string context, which is
	// what docauto_send's body template needs and call_api's does not.
	BodyJSON bool
	// RawBody is an already-rendered payload — the shape docauto_send hands
	// over, because it may wrap the rendered text in a multipart part before
	// anything goes on the wire. Its secret references and templates are
	// applied by the caller with renderOutboundText, so sendOutbound never
	// rescans it: a document's own text is data, not configuration.
	RawBody []byte
	// ContentType is sent as Content-Type when set; docauto_send's multipart
	// form carries the boundary-generating value here.
	ContentType string
	Vars        map[string]string
}

// outboundResult is what a governed send ended up with.
type outboundResult struct {
	// Suppressed is true when the ledger refused to let the request go out,
	// because the same business key was already handled. The caller records a
	// skipped step and walks on: a duplicate is not a failure.
	Suppressed bool
	// Reason explains a suppression or a block for the run step's detail.
	Reason string
	// CallID is the ledger row, present whenever the ledger was reached.
	CallID     *uuid.UUID
	StatusCode int
	// Body is the callee's answer, only when the node opted in to storing it.
	Body string
}

// sendOutbound makes an outbound request under the ledger's guard: claim, send,
// record. Every failure it returns is already sanitized, because the returned
// error text is what lands in RunStep.error and in the journal's last_error,
// both readable by anyone with workflows:read.
func (c *AutomationConsumer) sendOutbound(ctx context.Context, call outboundCall) (*outboundResult, error) {
	// Escaping applies to the substituted values, never to the reference the
	// author wrote, so a token placed in a query string arrives verbatim while
	// a task title containing '&' cannot add parameters the template did not
	// intend.
	renderedURL, err := c.renderOutboundText(ctx, call.ProjectID, call.URL, call.Vars, url.QueryEscape)
	if err != nil {
		return nil, fmt.Errorf("%s: url: %w", call.Label, err)
	}

	var body []byte
	if call.Body != nil {
		// A body template that stands inside JSON text escapes its substituted
		// values for a JSON string context; a plain one (call_api) is sent as
		// the author wrote it.
		var escape func(string) string
		if call.BodyJSON {
			escape = jsonStringEscape
		}
		rendered, err := c.renderOutboundText(ctx, call.ProjectID, *call.Body, call.Vars, escape)
		if err != nil {
			return nil, fmt.Errorf("%s: body: %w", call.Label, err)
		}
		body = []byte(rendered)
	} else if len(call.RawBody) > 0 {
		body = call.RawBody
	}

	headers := make(map[string]string, len(call.Headers))
	for k, v := range call.Headers {
		// Newlines are stripped from the rendered value so a task field can
		// never split the request into extra headers.
		rendered, err := c.renderOutboundText(ctx, call.ProjectID, v, call.Vars, vartemplate.StripNewlines)
		if err != nil {
			return nil, fmt.Errorf("%s: header %q: %w", call.Label, k, err)
		}
		headers[k] = rendered
	}

	// The ledger row is written with the request's location minus its query:
	// the journal must be able to say where a call went without reproducing a
	// token that was legitimately configured into the URL.
	host, path := redactLocation(renderedURL)
	res := &outboundResult{}

	if c.apiCalls != nil {
		key, err := c.dedupKey(ctx, call)
		if err != nil {
			return nil, err
		}
		claimID := uuid.New()
		claimed, err := c.apiCalls.Claim(ctx, automationdom.APICallClaim{
			ID:           claimID,
			ProjectID:    call.ProjectID,
			AutomationID: call.AutomationID,
			NodeID:       call.NodeID,
			Kind:         call.Kind,
			DedupKey:     key,
			RunID:        call.RunID,
			Method:       call.Method,
			Host:         host,
			Path:         path,
			ExpiresAt:    time.Now().Add(automationdom.APICallClaimWindow),
		})
		if err != nil {
			// The guard is unavailable, so the call is not made: on a payment
			// endpoint "we could not check" is not a licence to send anyway.
			return nil, fmt.Errorf("%s: idempotency ledger unavailable: %w", call.Label, err)
		}
		res.CallID = &claimed.CallID
		switch claimed.Outcome {
		case automationdom.ClaimDuplicate:
			res.Suppressed = true
			res.Reason = fmt.Sprintf("this call was already sent for %q (%s)", claimed.DedupKey, claimed.Status)
			return res, nil
		case automationdom.ClaimBlocked:
			// An earlier attempt's outcome is unknown. Failing loudly is the
			// useful behavior: the operator checks the callee and resets the
			// row, and until then the graph cannot silently repeat the call.
			return res, fmt.Errorf("%s: the previous attempt of %q has an unknown outcome — check the receiving system and reset the record (%s) before sending again",
				call.Label, claimed.DedupKey, claimed.CallID)
		}
	}

	req, err := http.NewRequestWithContext(ctx, call.Method, renderedURL, bytes.NewReader(body))
	if err != nil {
		// Nothing left this process, so the key is released for a retry.
		c.markFailed(ctx, call, res, "build request", "")
		// The text of a URL parse failure quotes the whole address, query
		// included, so it cannot be reported.
		return nil, withJournalRef(fmt.Errorf("%s: the url is not a valid request address", call.Label), res)
	}
	if call.ContentType != "" {
		req.Header.Set("Content-Type", call.ContentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// Sanitized before it is stored or reported: Go wraps a transport
		// failure in *url.Error, whose text quotes the whole URL, token included.
		safe := sanitizeTransportError(err)
		if requestNeverLeft(err) {
			// The guard refused the address, the name did not resolve, or the
			// connection was refused before it opened: the callee cannot have
			// acted on a request that never reached it, so the key is released
			// for the next run instead of held for a human.
			c.markFailed(ctx, call, res, safe.Error(), "")
		} else {
			// The request was handed to a live connection, so whether the callee
			// applied it is genuinely unknowable from here.
			c.markUnknown(ctx, call, res, safe.Error(), "")
		}
		return nil, withJournalRef(fmt.Errorf("%s: request failed: %w", call.Label, safe), res)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxCallAPIResponseBody+1))
	respBody := truncateBody(string(raw))
	res.StatusCode = resp.StatusCode

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		// A successful answer is only copied when the node asked for it: what a
		// МИС or 1С returns about a person is not something every automation
		// reader should get to see by default.
		res.Body = respBody
		if c.apiCalls != nil && res.CallID != nil {
			var stored string
			var expires *time.Time
			if call.Policy.SaveResponse {
				stored, expires = respBody, bodyExpiry()
			}
			if err := c.apiCalls.MarkSent(ctx, *res.CallID, call.RunID, resp.StatusCode, stored, expires); err != nil {
				c.log.Warn("automation consumer: ledger mark sent", "call_id", *res.CallID, "err", err)
			}
		}
		return res, nil

	case resp.StatusCode >= 500:
		// A 5xx from an ЭДО or bank gateway says nothing reliable about
		// whether it applied the request, so it is held like a transport
		// failure rather than released for an automatic retry.
		c.markUnknown(ctx, call, res, fmt.Sprintf("status %d", resp.StatusCode), respBody)
		return res, withJournalRef(c.refused(call, resp.StatusCode), res)

	default:
		// 3xx and 4xx are definitive refusals: nothing was accepted, so the
		// next run of the same case may try again immediately.
		c.markFailed(ctx, call, res, fmt.Sprintf("status %d", resp.StatusCode), respBody)
		return res, withJournalRef(c.refused(call, resp.StatusCode), res)
	}
}

// refused builds the step error for a non-2xx answer. It names the status and
// not the callee's body: that body is readable only through the connector
// permission, and quoting it here would put it in front of everyone with
// workflows:read, since RunStep.error is part of the run history the builder
// renders. withJournalRef attaches the row that does hold it.
func (c *AutomationConsumer) refused(call outboundCall, status int) error {
	return fmt.Errorf("%s: unexpected status %d, the answer is kept in the call journal", call.Label, status)
}

// bodyExpiry is the end of a stored response body's retention.
func bodyExpiry() *time.Time {
	at := time.Now().Add(automationdom.APICallBodyRetention)
	return &at
}

// truncateBody caps a callee's answer at maxCallAPIResponseBody, on a rune
// boundary: cutting a Cyrillic or emoji sequence in half yields bytes Postgres
// refuses to store as UTF-8 text, which would lose the whole row's body over its
// last character.
func truncateBody(s string) string {
	if len(s) <= maxCallAPIResponseBody {
		return s
	}
	cut := maxCallAPIResponseBody
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…(truncated)"
}

// withJournalRef appends the ledger row's id to an error the operator will read
// in the run history. Without it an 'unknown' row is invisible: the record that
// must be reset exists, and the only way to reach it would be to guess which
// automation node sent the failing call.
func withJournalRef(err error, res *outboundResult) error {
	if err == nil || res == nil || res.CallID == nil {
		return err
	}
	return fmt.Errorf("%w (call journal record %s)", err, *res.CallID)
}

// dedupKey renders the node's business key. An empty template falls back to the
// run id, which still catches a re-walk of the same run and still journals the
// call, and is what a node that predates the ledger keeps doing.
func (c *AutomationConsumer) dedupKey(ctx context.Context, call outboundCall) (string, error) {
	raw := strings.TrimSpace(call.Policy.IdempotencyKey)
	if raw == "" {
		return "run:" + call.RunID.String(), nil
	}
	// Refused, not resolved: the rendered key is stored on the journal row and
	// listed to anyone with workflows:read, so a reference here would publish
	// the credential. Activation rejects the same shape, but a node configured
	// before the ledger existed can still carry one, and its secret must not
	// leak just because validation never ran again.
	if strings.Contains(raw, httpsecretdom.RefPrefix) {
		return "", fmt.Errorf("%s: idempotency key must not reference a secret, the journal stores the rendered key", call.Label)
	}
	key := strings.TrimSpace(vartemplate.Render(raw, call.Vars))
	if key == "" {
		// An unresolved {{task.custom_field.x}} renders back as its own text,
		// but a template of nothing but whitespace would key every run of the
		// node together, which is worse than no key at all.
		return "run:" + call.RunID.String(), nil
	}
	if len(key) > automationdom.MaxDedupKeyLength {
		return "", fmt.Errorf("%s: idempotency key renders to %d characters, over the %d limit",
			call.Label, len(key), automationdom.MaxDedupKeyLength)
	}
	return key, nil
}

// markFailed/markUnknown keep the ledger consistent without changing the error
// the walk reports: a ledger that cannot be written must not turn a call whose
// own outcome IS known into a failed one, so both only log what they could not
// record.
func (c *AutomationConsumer) markFailed(ctx context.Context, call outboundCall, res *outboundResult, reason, body string) {
	if c.apiCalls == nil || res.CallID == nil {
		return
	}
	if err := c.apiCalls.MarkFailed(ctx, *res.CallID, call.RunID, reason, body, bodyExpiry()); err != nil {
		c.log.Warn("automation consumer: ledger mark failed", "call_id", *res.CallID, "err", err)
	}
}

func (c *AutomationConsumer) markUnknown(ctx context.Context, call outboundCall, res *outboundResult, reason, body string) {
	if c.apiCalls == nil || res.CallID == nil {
		return
	}
	if err := c.apiCalls.MarkUnknown(ctx, *res.CallID, call.RunID, reason, body, bodyExpiry()); err != nil {
		c.log.Warn("automation consumer: ledger mark unknown", "call_id", *res.CallID, "err", err)
	}
}

// redactLocation splits a rendered URL into what the journal may keep. A query
// string is where an integration's token most often sits, so it is dropped
// rather than truncated.
func redactLocation(rawURL string) (host, path string) {
	u, err := url.Parse(rawURL)
	if err != nil {
		// An unparsable URL still says something about where it was aimed, and
		// the request builder will reject it moments later.
		return "", ""
	}
	return u.Host, u.Path
}

// sanitizeTransportError rewrites Go's transport error so it cannot carry the
// request URL: net/http wraps errors in *url.Error, whose text is
// `Get "https://host/path?token=live-secret": ...`, and that string flows into
// RunStep.error, into the WARN log and into the journal. The operation and the
// underlying reason are what an operator needs; the address is already in the
// ledger row, minus its query.
func sanitizeTransportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %s", ue.Op, unwrapURLText(ue.Err))
	}
	return err
}

// unwrapURLText drops any URL a nested transport error reproduced.
func unwrapURLText(err error) string {
	var nested *url.Error
	if errors.As(err, &nested) {
		return nested.Err.Error()
	}
	return err.Error()
}

// requestNeverLeft reports the transport failures that prove the request did not
// reach the callee, which is the difference between a retryable 'failed' row and
// an 'unknown' one a human has to resolve. Only three things can say that: the
// name never resolved, the stack refused the connection before it opened, or the
// SSRF guard stopped the dial — everything else happened on a socket that may
// have carried the payload and lost the answer.
func requestNeverLeft(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	if errors.Is(err, netguard.ErrBlocked) {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH)
}
