package docauto

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// The line the form lifecycle draws between a draft and a version: an unfinished
// definition must be storable, because that is the state a person is in right
// after uploading a template — the document is there, the field list is what the
// markup pass has yet to produce. Completeness is a property of the version.

func TestValidateDefinitionAllowsADraftWithoutFields(t *testing.T) {
	templateID := uuid.New()
	form := &docautodom.Form{
		OutputFormat:   docautodom.FormatDOCX,
		TemplateFileID: &templateID,
	}
	if err := validateDefinition(form, false); err != nil {
		t.Fatalf("validateDefinition: %v, want an empty draft to save", err)
	}

	jsonForm := &docautodom.Form{OutputFormat: docautodom.FormatJSON}
	if err := validateDefinition(jsonForm, false); err != nil {
		t.Fatalf("json draft: %v, want an empty structure to save too", err)
	}
}

func TestValidateDefinitionStillRequiresATemplate(t *testing.T) {
	// Relaxing the field list must not have relaxed the file: without a template
	// there is nothing to mark up and nothing to fill.
	form := &docautodom.Form{OutputFormat: docautodom.FormatDOCX}
	if err := validateDefinition(form, false); !errors.Is(err, docautodom.ErrTemplateMissing) {
		t.Fatalf("err = %v, want ErrTemplateMissing", err)
	}
	// Uploading the template in the same request is what create does.
	if err := validateDefinition(form, true); err != nil {
		t.Fatalf("validateDefinition with a template in hand: %v", err)
	}
}

func TestValidateDefinitionChecksRulesOfAnEmptyDraft(t *testing.T) {
	templateID := uuid.New()
	form := &docautodom.Form{
		OutputFormat:   docautodom.FormatDOCX,
		TemplateFileID: &templateID,
		Rules:          []docautodom.Rule{{Kind: docautodom.RuleRequired, Field: "customer"}},
	}
	err := validateDefinition(form, false)
	if !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("err = %v, want the rule pointing at a field that does not exist to be refused", err)
	}
	if !strings.Contains(err.Error(), "customer") {
		t.Fatalf("err = %q, want it to name the field", err)
	}
}

// fakeFormRepo is the slice of the repository PublishForm touches before it
// reaches any markup: it hands back one stored draft and records whether a
// version was written.
type fakeFormRepo struct {
	docautodom.Repository // the methods this path must never reach

	form       *docautodom.Form
	published  bool
	publishErr error
}

func (f *fakeFormRepo) GetForm(context.Context, uuid.UUID, uuid.UUID) (*docautodom.Form, error) {
	return f.form, nil
}

func (f *fakeFormRepo) PublishForm(context.Context, *docautodom.Form, *docautodom.FormVersion) error {
	f.published = true
	return f.publishErr
}

func TestPublishFormRefusesAnEmptyDraft(t *testing.T) {
	templateID := uuid.New()
	repo := &fakeFormRepo{form: &docautodom.Form{
		OutputFormat:   docautodom.FormatDOCX,
		TemplateFileID: &templateID,
	}}
	s := &Service{repo: repo}

	_, _, err := s.PublishForm(context.Background(), uuid.New(), uuid.New(), uuid.New())
	if !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
	if !strings.Contains(err.Error(), "at least one field") {
		t.Fatalf("err = %q, want it to say what is missing", err)
	}
	if repo.published {
		t.Fatal("an empty draft must not become a version")
	}
}

func TestPublishFormWithOneFieldPassesTheCompletenessGate(t *testing.T) {
	// The other side of the rule: as soon as a field exists, publishing moves on to
	// checking the markup, so the change did not just relocate the old refusal.
	templateID := uuid.New()
	repo := &fakeFormRepo{form: &docautodom.Form{
		OutputFormat:   docautodom.FormatDOCX,
		TemplateFileID: &templateID,
		Fields:         []docautodom.Field{{Key: "customer", Type: docautodom.FieldText}},
	}}
	// fakeFiles refuses to open any artifact, which is how the test tells a
	// completeness refusal apart from the markup stage being reached.
	s := &Service{repo: repo, files: &fakeFiles{}}

	_, _, err := s.PublishForm(context.Background(), uuid.New(), uuid.New(), uuid.New())
	if err == nil {
		t.Fatal("want the markup stage to fail on an unreadable template")
	}
	if strings.Contains(err.Error(), "at least one field") {
		t.Fatalf("err = %v, want the completeness rule to stay out of the way", err)
	}
}
