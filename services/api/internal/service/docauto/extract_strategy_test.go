package docauto

import (
	"context"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// stubExtractor stands in for the model: it records every call so a test can
// assert the model was not asked at all, and answers a fixed value per field.
type stubExtractor struct {
	calls  int
	fields []string
	answer map[string]string
}

func (s *stubExtractor) Extract(_ context.Context, version *docautodom.FormVersion, _ string) (Extraction, error) {
	s.calls++
	s.fields = s.fields[:0]
	out := Extraction{
		Values:     make(map[string]string, len(version.Fields)),
		Confidence: make(map[string]float64, len(version.Fields)),
		Evidence:   make(map[string]string, len(version.Fields)),
	}
	for _, f := range version.Fields {
		s.fields = append(s.fields, f.Key)
		out.Values[f.Key] = s.answer[f.Key]
		out.Confidence[f.Key] = 0.8
	}
	return out, nil
}

func TestExtractFieldsStrategies(t *testing.T) {
	version := &docautodom.FormVersion{
		Fields: []docautodom.Field{
			{Key: "plate", Mask: plate},
			{Key: "driver"},
			{Key: "case_no", Search: `Дело\s+№\s*([\p{L}\d/-]+)`},
		},
	}
	text := "Дело № А40-12/2026. Автомобиль А111АА777."

	t.Run("auto skips the model when rules resolve everything", func(t *testing.T) {
		resolved := &docautodom.FormVersion{Fields: []docautodom.Field{version.Fields[0], version.Fields[2]}}
		stub := &stubExtractor{answer: map[string]string{"driver": "Иванов И.И."}}
		s := &Service{extractor: stub}

		out, err := s.extractFields(context.Background(), resolved, text, "")
		if err != nil {
			t.Fatalf("extractFields: %v", err)
		}
		if stub.calls != 0 {
			t.Fatalf("model called %d times, want 0", stub.calls)
		}
		if out.Values["plate"] != "А 111 АА 777" {
			t.Fatalf("plate = %q", out.Values["plate"])
		}
		if out.Confidence["plate"] != 1 || out.Evidence["plate"] == "" {
			t.Fatalf("a rule hit must be certain and evidenced: %+v", out)
		}
	})

	t.Run("auto asks the model only for what is left", func(t *testing.T) {
		stub := &stubExtractor{answer: map[string]string{"driver": "Иванов И.И."}}
		s := &Service{extractor: stub}

		out, err := s.extractFields(context.Background(), version, text, docautodom.StrategyAuto)
		if err != nil {
			t.Fatalf("extractFields: %v", err)
		}
		if stub.calls != 1 {
			t.Fatalf("model called %d times, want 1", stub.calls)
		}
		if len(stub.fields) != 1 || stub.fields[0] != "driver" {
			t.Fatalf("model saw %v, want only the driver", stub.fields)
		}
		if out.Values["driver"] != "Иванов И.И." {
			t.Fatalf("driver = %q", out.Values["driver"])
		}
		if out.Values["case_no"] != "А40-12/2026" {
			t.Fatalf("case_no = %q", out.Values["case_no"])
		}
	})

	t.Run("rules leaves the leftovers blank", func(t *testing.T) {
		stub := &stubExtractor{answer: map[string]string{"driver": "Иванов И.И."}}
		s := &Service{extractor: stub}

		out, err := s.extractFields(context.Background(), version, text, docautodom.StrategyRules)
		if err != nil {
			t.Fatalf("extractFields: %v", err)
		}
		if stub.calls != 0 {
			t.Fatalf("model called %d times, want 0", stub.calls)
		}
		if out.Values["driver"] != "" || out.Confidence["driver"] != -1 {
			t.Fatalf("driver = %q/%v, want blank and unknown", out.Values["driver"], out.Confidence["driver"])
		}
	})

	t.Run("llm extracts every field", func(t *testing.T) {
		stub := &stubExtractor{answer: map[string]string{"plate": "Х 000 ХХ 000", "driver": "Петров"}}
		s := &Service{extractor: stub}

		out, err := s.extractFields(context.Background(), version, text, docautodom.StrategyLLM)
		if err != nil {
			t.Fatalf("extractFields: %v", err)
		}
		if stub.calls != 1 || len(stub.fields) != 3 {
			t.Fatalf("model calls=%d fields=%v, want one call with all three", stub.calls, stub.fields)
		}
		if out.Values["plate"] != "Х 000 ХХ 000" {
			t.Fatalf("the model's own answer must win in llm mode, got %q", out.Values["plate"])
		}
	})

	t.Run("unknown strategy is rejected", func(t *testing.T) {
		s := &Service{extractor: &stubExtractor{}}
		if _, err := s.extractFields(context.Background(), version, text, "python"); err == nil {
			t.Fatal("an unknown strategy must be rejected")
		}
	})
}
