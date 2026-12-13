package automationsvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
)

// fakeSecretAvailability is the store as validation sees it: it answers the one
// question a node config can ask and records that it was asked, which is what
// lets a test tell "the reference was checked" from "the reference was waved
// through because nothing was wired".
type fakeSecretAvailability struct {
	// unusable holds ids this project may not reference — another project's
	// secret or one that was deleted.
	unusable map[uuid.UUID]bool
	asked    []uuid.UUID
}

func (f *fakeSecretAvailability) Available(_ context.Context, _ uuid.UUID, id uuid.UUID) error {
	f.asked = append(f.asked, id)
	if f.unusable != nil && f.unusable[id] {
		return httpsecretdom.ErrNotFound
	}
	return nil
}

// callAPI validates a call_api config and returns the error untouched, so each
// test can state the sentinel it expects rather than the sentence around it.
func callAPI(svc *Service, projectID uuid.UUID, cfg automationdom.ActionConfig, strict bool) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		panic(err)
	}
	return svc.validateActionConfig(context.TODO(), projectID, automationdom.ActionCallAPI, raw, strict)
}

// TestValidateOutbound_LiteralCredentialHeaderIsRejected is the rule the whole
// change exists for: a credential written straight into the config is visible to
// everyone who can read the workflow, because the builder round-trips the node it
// loaded. Activation refuses it and names the fix.
func TestValidateOutbound_LiteralCredentialHeaderIsRejected(t *testing.T) {
	svc := &Service{}
	cfg := automationdom.ActionConfig{
		Method:  "POST",
		URL:     "https://edo.example.com/invoice",
		Headers: map[string]string{"Authorization": "Bearer tok_live_9f3a"},
	}
	err := callAPI(svc, uuid.Nil, cfg, true)
	if !errors.Is(err, httpsecretdom.ErrValueInConfig) {
		t.Fatalf("literal credential err = %v, want ErrValueInConfig", err)
	}
	// The message is rendered in the builder and stored in the run's error, so it
	// must point at the header without repeating what it holds.
	if strings.Contains(err.Error(), "tok_live_9f3a") {
		t.Fatalf("the rejection quotes the credential: %v", err)
	}
	if !strings.Contains(err.Error(), "Authorization") {
		t.Fatalf("the rejection must name the header to fix, got %v", err)
	}
	// A half-typed node is saved on every keystroke, so nothing is refused before
	// the graph claims it can run.
	if err := callAPI(svc, uuid.Nil, cfg, false); err != nil {
		t.Fatalf("a draft must stay savable, got %v", err)
	}
}

func TestValidateOutbound_HeaderNamesThatAreChecked(t *testing.T) {
	svc := &Service{}
	// Every spelling of a credential header name is caught, and a name that is
	// not one of them is left alone: rejecting "X-Request-Id: 550e8400-..."
	// would break working integrations to guard against a guess.
	for _, name := range []string{"Authorization", "authorization", " X-Api-Key ", "Proxy-Authorization"} {
		cfg := automationdom.ActionConfig{
			Method: "POST", URL: "https://edo.example.com/invoice",
			Headers: map[string]string{name: "tok_live_9f3a"},
		}
		if err := callAPI(svc, uuid.Nil, cfg, true); !errors.Is(err, httpsecretdom.ErrValueInConfig) {
			t.Fatalf("header %q: err = %v, want ErrValueInConfig", name, err)
		}
	}
	for _, name := range []string{"Content-Type", "X-Idempotency-Key", "X-Signature-Alg"} {
		cfg := automationdom.ActionConfig{
			Method: "POST", URL: "https://edo.example.com/invoice",
			Headers: map[string]string{name: "application/json"},
		}
		if err := callAPI(svc, uuid.Nil, cfg, true); err != nil {
			t.Fatalf("non-credential header %q rejected: %v", name, err)
		}
	}
}

// TestValidateOutbound_ValueThatIsNotALiteral is the other half of the rule: a
// header whose value arrives at run time, or names a secret, is exactly what the
// config is supposed to hold.
func TestValidateOutbound_ValueThatIsNotALiteral(t *testing.T) {
	svc := &Service{}
	ref := httpsecretdom.Ref(uuid.New())
	for _, value := range []string{
		"Bearer {{vars.token}}",       // the worker renders it
		"{{task.custom_field.token}}", // same, without a scheme prefix
		ref,                           // a reference, not a value
		"",                            // an empty header is nobody's credential
		"   ",                         // and neither is a blank one
	} {
		cfg := automationdom.ActionConfig{
			Method: "POST", URL: "https://edo.example.com/invoice",
			Headers: map[string]string{"Authorization": value},
		}
		if err := callAPI(svc, uuid.Nil, cfg, true); err != nil {
			t.Fatalf("header value %q rejected: %v", value, err)
		}
	}
}

// TestValidateOutbound_SecretRefShapeIsValidated covers what the render at send
// time cannot recover: a reference that names no row must fail while the author
// is still looking at the node, not be shipped to the callee verbatim.
func TestValidateOutbound_SecretRefShapeIsValidated(t *testing.T) {
	svc := &Service{}
	// A reference is scanned out of the field wherever it sits, so a url or a
	// body may surround it with text; what has to be exact is the id itself.
	broken := []string{
		httpsecretdom.RefPrefix + strings.Repeat("z", 36), // right length, not a uuid
		httpsecretdom.RefPrefix + "1234",                  // cut short by a reload
		httpsecretdom.RefPrefix,                           // the picker's empty state
	}
	for _, raw := range broken {
		// The same reference is illegal in each of the three places it may
		// appear, and a field that is not a credential header must still be
		// checked — which is why the header name here is an ordinary one.
		cases := []struct {
			field string
			cfg   automationdom.ActionConfig
		}{
			{"url", automationdom.ActionConfig{Method: "GET", URL: "https://api.example.com/pay?token=" + raw}},
			{"header", automationdom.ActionConfig{Method: "GET", URL: "https://api.example.com/pay", Headers: map[string]string{"X-Signature": raw}}},
			{"body", automationdom.ActionConfig{Method: "POST", URL: "https://api.example.com/pay", Body: `{"token":"` + raw + `"}`}},
		}
		for _, tc := range cases {
			err := callAPI(svc, uuid.Nil, tc.cfg, true)
			if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
				t.Fatalf("%s with %q: err = %v, want ErrNodeConfigInvalid", tc.field, raw, err)
			}
			// It is a broken reference, not a literal credential: the author
			// is doing the right thing and needs the right advice.
			if errors.Is(err, httpsecretdom.ErrValueInConfig) {
				t.Fatalf("%s with %q reported the literal-value rule: %v", tc.field, raw, err)
			}
		}
	}
}

// TestValidateOutbound_UnusableSecretStopsActivation is the scope check: the
// reference is well-formed but names a row this project cannot use, so the
// graph's promise to run is false.
func TestValidateOutbound_UnusableSecretStopsActivation(t *testing.T) {
	projectID := uuid.New()
	fine, foreign := uuid.New(), uuid.New()
	store := &fakeSecretAvailability{unusable: map[uuid.UUID]bool{foreign: true}}
	svc := &Service{}
	svc.WithHTTPSecrets(store)

	good := automationdom.ActionConfig{
		Method: "POST", URL: "https://edo.example.com/invoice",
		Headers: map[string]string{"Authorization": httpsecretdom.Ref(fine)},
		Body:    `{"token":"` + httpsecretdom.Ref(fine) + `"}`,
	}
	if err := callAPI(svc, projectID, good, true); err != nil {
		t.Fatalf("a usable secret rejected: %v", err)
	}

	bad := automationdom.ActionConfig{
		Method: "POST", URL: "https://edo.example.com/invoice",
		Headers: map[string]string{"Authorization": httpsecretdom.Ref(foreign)},
	}
	err := callAPI(svc, projectID, bad, true)
	if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("foreign secret err = %v, want ErrNodeConfigInvalid", err)
	}
	// The answer is the same one a missing row gets, so validation cannot be used
	// to discover which ids exist in another project.
	if !strings.Contains(err.Error(), "does not exist in this project") {
		t.Fatalf("err = %v, want the neutral wording", err)
	}
	if len(store.asked) == 0 || store.asked[len(store.asked)-1] != foreign {
		t.Fatalf("the store was asked for %v, want the referenced id", store.asked)
	}

	// Without a wired store the shape is still policed and the scope is not, so
	// an unwired test deployment does not silently lose both checks.
	plain := &Service{}
	if err := callAPI(plain, projectID, bad, true); err != nil {
		t.Fatalf("without a store the shape must still pass, got %v", err)
	}
	if err := callAPI(plain, projectID, automationdom.ActionConfig{
		Method: "GET", URL: "https://edo.example.com/invoice",
		Headers: map[string]string{"X-Signature": "secret:not-an-id"},
	}, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("without a store a malformed reference must still fail, got %v", err)
	}
}

// TestValidateOutbound_ChecksEveryReferenceInOneField guards the scanning loop:
// stopping after the first match would let a second, unusable reference through.
func TestValidateOutbound_ChecksEveryReferenceInOneField(t *testing.T) {
	projectID := uuid.New()
	first, second := uuid.New(), uuid.New()
	store := &fakeSecretAvailability{unusable: map[uuid.UUID]bool{second: true}}
	svc := &Service{}
	svc.WithHTTPSecrets(store)

	cfg := automationdom.ActionConfig{
		Method: "POST", URL: "https://edo.example.com/invoice",
		Body: `{"user":"` + httpsecretdom.Ref(first) + `","pass":"` + httpsecretdom.Ref(second) + `"}`,
	}
	err := callAPI(svc, projectID, cfg, true)
	if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("second reference slipped through: %v", err)
	}
	if len(store.asked) != 2 || store.asked[0] != first || store.asked[1] != second {
		t.Fatalf("store was asked for %v, want both ids in order", store.asked)
	}

	// Text between and after references must not confuse the scan.
	both := uuid.New()
	available := &Service{}
	available.WithHTTPSecrets(&fakeSecretAvailability{})
	cfg = automationdom.ActionConfig{
		Method: "POST", URL: "https://edo.example.com/invoice",
		Body: "a" + httpsecretdom.Ref(both) + "b" + httpsecretdom.Ref(both) + "c",
	}
	if err := callAPI(available, projectID, cfg, true); err != nil {
		t.Fatalf("references surrounded by text rejected: %v", err)
	}
}

// TestValidateOutbound_IdempotencyKeyRules: the ledger stores the rendered key
// and lists it to anyone with workflows:read, so a key that references a secret
// would put the credential in the journal. It is refused, not resolved.
func TestValidateOutbound_IdempotencyKeyRules(t *testing.T) {
	svc := &Service{}
	base := automationdom.ActionConfig{Method: "POST", URL: "https://edo.example.com/invoice"}

	noKey := base
	if err := callAPI(svc, uuid.Nil, noKey, true); err != nil {
		t.Fatalf("an absent key must be valid, got %v", err)
	}

	templated := base
	templated.IdempotencyKey = "order-{{task.id}}"
	if err := callAPI(svc, uuid.Nil, templated, true); err != nil {
		t.Fatalf("a business key must be valid, got %v", err)
	}

	secretKey := base
	secretKey.IdempotencyKey = "order-" + httpsecretdom.Ref(uuid.New())
	err := callAPI(svc, uuid.Nil, secretKey, true)
	if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("secret-referencing key err = %v, want ErrNodeConfigInvalid", err)
	}
	if !strings.Contains(err.Error(), "idempotency_key") {
		t.Fatalf("err = %v, want it to name the field to fix", err)
	}

	atLimit := base
	atLimit.IdempotencyKey = strings.Repeat("k", automationdom.MaxDedupKeyLength)
	if err := callAPI(svc, uuid.Nil, atLimit, true); err != nil {
		t.Fatalf("a key at the limit must be valid, got %v", err)
	}
	over := base
	over.IdempotencyKey = strings.Repeat("k", automationdom.MaxDedupKeyLength+1)
	if err := callAPI(svc, uuid.Nil, over, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("over-long key err = %v, want ErrNodeConfigInvalid", err)
	}

	// Trimming is what the worker stores, so the limit is measured the same way.
	padded := base
	padded.IdempotencyKey = "  \n" + strings.Repeat("k", automationdom.MaxDedupKeyLength+1)
	if err := callAPI(svc, uuid.Nil, padded, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("an over-long key hidden by whitespace must still fail, got %v", err)
	}
}

// TestValidateOutbound_AppliesToDocautoSend keeps the two outbound blocks from
// drifting: a document pushed to an ЭДО gateway leaks its token just as easily
// as a call_api does.
func TestValidateOutbound_AppliesToDocautoSend(t *testing.T) {
	projectID := uuid.New()
	foreign := uuid.New()
	svc := &Service{}
	svc.WithHTTPSecrets(&fakeSecretAvailability{unusable: map[uuid.UUID]bool{foreign: true}})
	send := func(cfg automationdom.DocautoSendAction, strict bool) error {
		raw, err := json.Marshal(automationdom.ActionConfig{DocautoSend: &cfg})
		if err != nil {
			panic(err)
		}
		return svc.validateActionConfig(context.TODO(), projectID, automationdom.ActionDocautoSendDocument, raw, strict)
	}

	literal := automationdom.DocautoSendAction{
		URL: "https://edo.example.com/documents", Method: "POST",
		Headers: map[string]string{"Authorization": "Bearer tok_live_9f3a"},
	}
	if err := send(literal, true); !errors.Is(err, httpsecretdom.ErrValueInConfig) {
		t.Fatalf("docauto literal credential err = %v, want ErrValueInConfig", err)
	}
	if err := send(literal, false); err != nil {
		t.Fatalf("a docauto draft must stay savable, got %v", err)
	}

	secretInKey := automationdom.DocautoSendAction{
		URL: "https://edo.example.com/documents", Method: "POST",
		OutboundPolicy: automationdom.OutboundPolicy{IdempotencyKey: httpsecretdom.Ref(foreign)},
	}
	if err := send(secretInKey, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("docauto secret-referencing key err = %v, want ErrNodeConfigInvalid", err)
	}

	unusable := automationdom.DocautoSendAction{
		URL: "https://edo.example.com/documents", Method: "POST",
		Headers: map[string]string{"Authorization": httpsecretdom.Ref(foreign)},
	}
	if err := send(unusable, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("docauto foreign secret err = %v, want ErrNodeConfigInvalid", err)
	}

	usable := automationdom.DocautoSendAction{
		URL: "https://edo.example.com/documents", Method: "POST",
		Headers: map[string]string{"Authorization": httpsecretdom.Ref(uuid.New())},
		Body:    `{"doc":"{{task.id}}"}`,
		OutboundPolicy: automationdom.OutboundPolicy{
			IdempotencyKey: "doc-{{task.id}}", SaveResponse: true,
		},
	}
	if err := send(usable, true); err != nil {
		t.Fatalf("a well-formed docauto send rejected: %v", err)
	}
}
