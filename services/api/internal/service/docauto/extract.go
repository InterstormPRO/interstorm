package docauto

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	"github.com/Paca-AI/api/internal/platform/llm"
)

// TextCompleter is the slice of the OpenAI-compatible chat client extraction
// needs. Keeping it as an interface lets the pipeline be tested without a
// model, and lets the extractor sit on top of platform/llm.
type TextCompleter interface {
	Chat(ctx context.Context, system, user string, maxTokens int) (string, error)
}

// LLMCompleter adapts platform/llm.Client to TextCompleter.
type LLMCompleter struct {
	client *llm.Client
}

// NewLLMCompleter wraps a platform/llm client. A nil client yields a
// completer whose calls fail with ErrProviderNotConfigured instead of
// panicking, so an unconfigured installation keeps working.
func NewLLMCompleter(client *llm.Client) LLMCompleter {
	return LLMCompleter{client: client}
}

// Chat implements TextCompleter.
func (c LLMCompleter) Chat(ctx context.Context, system, user string, maxTokens int) (string, error) {
	if c.client == nil {
		return "", docautodom.ErrProviderNotConfigured
	}
	return c.client.Chat(ctx, []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}, maxTokens)
}

// Extraction is what the model returned for one document: the value per field,
// its self-reported confidence (0..1, -1 when absent) and the verbatim snippet
// that evidences it.
type Extraction struct {
	Values     map[string]string
	Confidence map[string]float64
	Evidence   map[string]string
}

// Extractor turns recognised text into field values.
type Extractor interface {
	Extract(ctx context.Context, version *docautodom.FormVersion, ocrText string) (Extraction, error)
}

// maxExtractChars keeps the prompt bounded on very long scans; the tail of a
// 30-page document rarely holds the fields of the first form page.
const maxExtractChars = 40000

// LLMExtractor asks an OpenAI-compatible chat model for a strict JSON answer.
type LLMExtractor struct {
	client TextCompleter
}

// NewLLMExtractor builds the extractor over the configured chat client.
func NewLLMExtractor(client TextCompleter) *LLMExtractor {
	return &LLMExtractor{client: client}
}

const extractSystemPrompt = `Ты извлекаешь значения полей из текста, распознанного со скана печатного документа.
Правила:
1. Используй только текст документа. Ничего не додумывай и не нормализуй сверх указанного.
2. Пустая строка в значении означает "в документе этого нет".
3. confidence — твоя уверенность от 0 до 1, честно: 0.9+ только когда значение однозначно.
4. evidence — дословный фрагмент распознанного текста, откуда взято значение (до 200 символов).
5. Ответ — строго JSON без пояснений и без markdown:
{"values":{"ключ":{"value":"...","confidence":0.0,"evidence":"..."}}}
Ключи — ровно те, что перечислены в списке полей.`

// Extract builds the prompt from the version's field hints and parses the
// model's answer tolerantly (code fences are stripped; missing fields become
// empty values so the required rule reports them).
func (e *LLMExtractor) Extract(ctx context.Context, version *docautodom.FormVersion, ocrText string) (Extraction, error) {
	if e == nil || e.client == nil {
		return Extraction{}, docautodom.ErrProviderNotConfigured
	}
	if strings.TrimSpace(ocrText) == "" {
		return Extraction{}, fmt.Errorf("%w: empty OCR text", docautodom.ErrProviderFailed)
	}
	type fieldSpec struct {
		Key   string `json:"key"`
		Label string `json:"label,omitempty"`
		Type  string `json:"type,omitempty"`
		Hint  string `json:"hint,omitempty"`
	}
	specs := make([]fieldSpec, 0, len(version.Fields))
	for _, f := range version.Fields {
		specs = append(specs, fieldSpec{Key: f.Key, Label: f.Label, Type: string(f.Type), Hint: f.Hint})
	}
	fieldsJSON, err := json.Marshal(specs)
	if err != nil {
		return Extraction{}, fmt.Errorf("docauto: encode field list: %w", err)
	}
	text := ocrText
	if len(text) > maxExtractChars {
		text = text[:maxExtractChars]
	}
	user := "Поля:\n" + string(fieldsJSON) + "\n\nТекст документа:\n" + text

	answer, err := e.client.Chat(ctx, extractSystemPrompt, user, 4000)
	if err != nil {
		return Extraction{}, fmt.Errorf("%w: %v", docautodom.ErrProviderFailed, err)
	}
	return parseExtraction(answer, version.Fields)
}

type extractionAnswer struct {
	Values map[string]struct {
		Value      string   `json:"value"`
		Confidence *float64 `json:"confidence"`
		Evidence   string   `json:"evidence"`
	} `json:"values"`
}

// parseExtraction decodes the model output, tolerating markdown fences and
// missing keys. Every field of the form appears in the result.
func parseExtraction(answer string, fields []docautodom.Field) (Extraction, error) {
	clean := strings.TrimSpace(answer)
	if strings.HasPrefix(clean, "```") {
		if i := strings.Index(clean, "\n"); i >= 0 {
			clean = clean[i+1:]
		}
		if i := strings.LastIndex(clean, "```"); i >= 0 {
			clean = clean[:i]
		}
	}
	start, end := strings.Index(clean, "{"), strings.LastIndex(clean, "}")
	if start < 0 || end <= start {
		return Extraction{}, fmt.Errorf("%w: model answer is not JSON", docautodom.ErrProviderFailed)
	}
	var parsed extractionAnswer
	if err := json.Unmarshal([]byte(clean[start:end+1]), &parsed); err != nil {
		return Extraction{}, fmt.Errorf("%w: decode model answer: %v", docautodom.ErrProviderFailed, err)
	}
	res := Extraction{
		Values:     make(map[string]string, len(fields)),
		Confidence: make(map[string]float64, len(fields)),
		Evidence:   make(map[string]string, len(fields)),
	}
	for _, f := range fields {
		got, ok := parsed.Values[f.Key]
		if !ok {
			res.Values[f.Key] = ""
			res.Confidence[f.Key] = -1
			continue
		}
		res.Values[f.Key] = strings.TrimSpace(got.Value)
		res.Confidence[f.Key] = -1
		if got.Confidence != nil {
			res.Confidence[f.Key] = *got.Confidence
		}
		if got.Evidence != "" {
			res.Evidence[f.Key] = truncateRunes(got.Evidence, 200)
		}
	}
	return res, nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
