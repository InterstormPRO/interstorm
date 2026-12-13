package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// The run history is where an operator looks when a document block did something
// surprising, so the degradation the pipeline worked around has to reach the
// step's output — otherwise the only place it exists is the API process log.

func TestApplyDocautoKeepsDegradationInStepOutput(t *testing.T) {
	formID := uuid.New()
	docID := uuid.New()
	stub := &docautoVarsStub{doc: &docautodom.Document{
		ID:     docID,
		Status: docautodom.DocumentParsed,
		Warnings: []docautodom.Warning{{
			Code:    docautodom.WarnExtractionProviderMissing,
			Message: "модель не настроена",
		}},
	}}
	c := &AutomationConsumer{docauto: stub}

	applied, detail, err := c.applyDocauto(context.Background(), uuid.New(),
		&taskdom.Task{ID: uuid.New()}, automationdom.ActionDocautoParseScan,
		&automationdom.DocautoAction{FormID: &formID}, "Сортировка багов")
	if err != nil {
		t.Fatalf("applyDocauto: %v, want a degraded success", err)
	}
	if !applied {
		t.Fatal("applied = false, want the document block counted as run")
	}

	var out struct {
		DocumentID string `json:"docauto_document_id"`
		Status     string `json:"docauto_status"`
		Warnings   []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(detail, &out); err != nil {
		t.Fatalf("detail = %s: %v", detail, err)
	}
	if out.DocumentID != docID.String() || out.Status != string(docautodom.DocumentParsed) {
		t.Fatalf("detail = %+v, want the document the block produced", out)
	}
	if len(out.Warnings) != 1 || out.Warnings[0].Code != docautodom.WarnExtractionProviderMissing {
		t.Fatalf("warnings = %+v, want the degradation the UI renders", out.Warnings)
	}
}

func TestApplyDocautoWithoutDegradationSaysNothing(t *testing.T) {
	// An empty warning list must be absent rather than null: the step reader
	// distinguishes "ran clean" from "ran degraded" by presence.
	formID := uuid.New()
	c := &AutomationConsumer{docauto: &docautoVarsStub{doc: &docautodom.Document{
		ID:     uuid.New(),
		Status: docautodom.DocumentParsed,
	}}}

	_, detail, err := c.applyDocauto(context.Background(), uuid.New(),
		&taskdom.Task{ID: uuid.New()}, automationdom.ActionDocautoFillForm,
		&automationdom.DocautoAction{FormID: &formID}, "Формирование")
	if err != nil {
		t.Fatalf("applyDocauto: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(detail, &out); err != nil {
		t.Fatalf("detail = %s: %v", detail, err)
	}
	if _, ok := out["warnings"]; ok {
		t.Fatalf("detail = %v, want no warnings key", out)
	}
}
