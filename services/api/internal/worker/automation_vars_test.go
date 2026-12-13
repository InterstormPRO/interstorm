package worker

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// docautoVarsStub stands in for the docauto service's run-time surface when a
// test only cares about the vars a block publishes, or about what the send
// block puts on the wire.
type docautoVarsStub struct {
	doc             *docautodom.Document
	askedDocumentID *uuid.UUID
	fileName        string
	fileType        string
	data            []byte
	err             error
}

func (s *docautoVarsStub) ParseTaskDocument(context.Context, docautodom.ParseInput) (*docautodom.Document, error) {
	return s.doc, s.err
}

func (s *docautoVarsStub) FillTaskDocument(context.Context, docautodom.FillInput) (*docautodom.Document, error) {
	return s.doc, s.err
}

func (s *docautoVarsStub) VerifyTaskDocument(context.Context, docautodom.VerifyInput) (*docautodom.Document, error) {
	return s.doc, s.err
}

func (s *docautoVarsStub) LatestTaskDocument(context.Context, uuid.UUID, uuid.UUID) (*docautodom.Document, error) {
	return s.doc, s.err
}

func (s *docautoVarsStub) TaskDocument(_ context.Context, _, _ uuid.UUID, documentID *uuid.UUID) (*docautodom.Document, error) {
	s.askedDocumentID = documentID
	return s.doc, s.err
}

func (s *docautoVarsStub) DocumentOutputFile(context.Context, uuid.UUID, uuid.UUID) (string, string, []byte, error) {
	return s.fileName, s.fileType, s.data, s.err
}

func TestTemplateScalarRendersWholeNumbersAndJSON(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"nil", nil, ""},
		{"string", "A 111 AA 777", "A 111 AA 777"},
		{"whole float", float64(42), "42"},
		{"fractional float", 1.5, "1.5"},
		{"bool", true, "true"},
		{"int", 7, "7"},
		{"list", []any{"a", "b"}, `["a","b"]`},
		{"object", map[string]any{"k": "v"}, `{"k":"v"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := templateScalar(tc.value); got != tc.want {
				t.Fatalf("templateScalar(%v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestDocautoTemplateVarsFlattensDocument(t *testing.T) {
	docID := uuid.New()
	outputID := uuid.New()
	doc := &docautodom.Document{
		ID:           docID,
		Status:       docautodom.DocumentDisputed,
		OutputFileID: &outputID,
		Values:       map[string]string{"plate": "A111AA777", "sum": "1000"},
		Issues: []docautodom.Issue{
			{Field: "sum", Code: "regex", Message: "does not match the mask"},
			{Code: "missing", Message: "date is empty"},
		},
		Disagreements: []docautodom.Disagreement{
			{Field: "plate", Label: "Номер машины", Code: "not_in_source", Value: "A111AA777", Message: "not in the scan"},
		},
	}

	vars := docautoTemplateVars(doc)

	want := map[string]string{
		"docauto.document_id":        docID.String(),
		"docauto.status":             string(docautodom.DocumentDisputed),
		"docauto.issue_count":        "2",
		"docauto.issues":             "sum: does not match the mask; date is empty",
		"docauto.disagreement_count": "1",
		"docauto.disagreements":      "Номер машины: not in the scan [A111AA777]",
		"docauto.output_file_id":     outputID.String(),
		"docauto.field.plate":        "A111AA777",
		"docauto.field.sum":          "1000",
	}
	for key, value := range want {
		if vars[key] != value {
			t.Errorf("vars[%q] = %q, want %q", key, vars[key], value)
		}
	}
	if _, ok := vars["docauto.source_file_id"]; ok {
		t.Errorf("source_file_id must be omitted when the document has no source file")
	}
}

func TestDocautoTemplateVarsEmptyListsRenderBlank(t *testing.T) {
	vars := docautoTemplateVars(&docautodom.Document{ID: uuid.New(), Status: docautodom.DocumentFilled})
	if vars["docauto.issues"] != "" || vars["docauto.disagreements"] != "" {
		t.Fatalf("empty lists must render as empty strings, got %q / %q",
			vars["docauto.issues"], vars["docauto.disagreements"])
	}
	if vars["docauto.issue_count"] != "0" || vars["docauto.disagreement_count"] != "0" {
		t.Fatalf("counts must be zero, got %q / %q",
			vars["docauto.issue_count"], vars["docauto.disagreement_count"])
	}
}

func TestWalkerPublishesDocautoVarsForLaterNodes(t *testing.T) {
	runID := uuid.New()
	taskID := uuid.New()
	w := &walker{
		consumer: &AutomationConsumer{docauto: &docautoVarsStub{doc: &docautodom.Document{
			ID:     uuid.New(),
			Status: docautodom.DocumentFilled,
			Values: map[string]string{"sum": "1000"},
		}}},
		projectID: uuid.New(),
		task:      &taskdom.Task{ID: taskID, Title: "Подготовить документ"},
		runID:     runID,
	}

	w.publishDocautoVars(context.Background())

	vars := w.templateVars(context.Background())
	if vars["docauto.status"] != string(docautodom.DocumentFilled) {
		t.Errorf("docauto.status = %q", vars["docauto.status"])
	}
	if vars["docauto.field.sum"] != "1000" {
		t.Errorf("docauto.field.sum = %q", vars["docauto.field.sum"])
	}
	if vars["task.id"] != taskID.String() {
		t.Errorf("task.id = %q", vars["task.id"])
	}
	if vars["automation.run_id"] != runID.String() {
		t.Errorf("automation.run_id = %q", vars["automation.run_id"])
	}
}

func TestWalkerPublishesNothingWithoutADocument(t *testing.T) {
	w := &walker{
		consumer:  &AutomationConsumer{docauto: &docautoVarsStub{err: docautodom.ErrDocumentNotFound}},
		projectID: uuid.New(),
		task:      &taskdom.Task{ID: uuid.New()},
		runID:     uuid.New(),
	}

	w.publishDocautoVars(context.Background())

	if len(w.blockVars) != 0 {
		t.Fatalf("a task without a document must publish no vars, got %v", w.blockVars)
	}
}

func TestTemplateVarsIncludeCustomFields(t *testing.T) {
	w := &walker{
		consumer: &AutomationConsumer{},
		task: &taskdom.Task{
			ID:    uuid.New(),
			Title: "Платёж",
			CustomFields: map[string]any{
				"payment_id": "PAY-42",
				"amount":     float64(1000),
				"empty":      "",
			},
		},
		runID: uuid.New(),
	}

	vars := w.templateVars(context.Background())

	if vars["task.custom_field.payment_id"] != "PAY-42" {
		t.Errorf("task.custom_field.payment_id = %q", vars["task.custom_field.payment_id"])
	}
	if vars["task.custom_field.amount"] != "1000" {
		t.Errorf("task.custom_field.amount = %q", vars["task.custom_field.amount"])
	}
	if vars["task.custom_field.empty"] != "" {
		t.Errorf("task.custom_field.empty = %q", vars["task.custom_field.empty"])
	}
}

func TestWalkContextCarriesBlockVars(t *testing.T) {
	w := &walker{blockVars: map[string]string{"docauto.status": "filled"}}

	walkCtx := w.walkContext()
	if walkCtx.BlockVars["docauto.status"] != "filled" {
		t.Fatalf("walk context dropped block vars: %v", walkCtx.BlockVars)
	}

	resumed := &walker{blockVars: walkCtx.BlockVars}
	if got := resumed.templateVars(context.Background())["docauto.status"]; got != "filled" {
		t.Fatalf("resumed walk lost docauto.status: %q", got)
	}
	if strings.TrimSpace(resumed.templateVars(context.Background())["docauto.issues"]) != "" {
		t.Fatalf("unexpected issues var on a walk with no document")
	}
}
