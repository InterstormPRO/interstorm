package docauto

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/llm"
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
// that evidences it. Rows carries one list of records per repeating group —
// the table rows a scan shows, which no single-value field can hold. Warnings
// reports a provider the pass had to do without.
type Extraction struct {
	Values     map[string]string
	Confidence map[string]float64
	Evidence   map[string]string
	Rows       map[string][]map[string]string
	Warnings   []docautodom.Warning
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
	if groups := repeatGroupSpecs(version.Fields); len(groups) > 0 {
		groupsJSON, err := json.Marshal(groups)
		if err != nil {
			return Extraction{}, fmt.Errorf("docauto: encode repeat groups: %w", err)
		}
		user = "Поля:\n" + string(fieldsJSON) +
			"\n\nПовторяющиеся группы (строки таблиц):\n" + string(groupsJSON) +
			"\nСтроки каждой группы верни массивом в repeats, ключи — из fields группы:" +
			" {\"repeats\":{\"<group>\":[{\"<ключ>\":\"<значение>\"}]}}." +
			"\n\nТекст документа:\n" + text
	}

	answer, err := e.client.Chat(ctx, extractSystemPrompt, user, 4000)
	if err != nil {
		return Extraction{}, fmt.Errorf("%w: %v", docautodom.ErrProviderFailed, err)
	}
	return parseExtraction(answer, version.Fields)
}

// repeatGroupSpec is one table the model is asked to return row by row.
type repeatGroupSpec struct {
	Group  string   `json:"group"`
	Fields []string `json:"fields"`
}

// repeatGroupSpecs groups the repeat fields by their group, in form order.
func repeatGroupSpecs(fields []docautodom.Field) []repeatGroupSpec {
	index := map[string]int{}
	var specs []repeatGroupSpec
	for _, f := range fields {
		if f.Repeat == "" {
			continue
		}
		at, ok := index[f.Repeat]
		if !ok {
			index[f.Repeat] = len(specs)
			specs = append(specs, repeatGroupSpec{Group: f.Repeat})
			at = len(specs) - 1
		}
		specs[at].Fields = append(specs[at].Fields, f.Key)
	}
	return specs
}

type extractionAnswer struct {
	Values map[string]struct {
		Value      string   `json:"value"`
		Confidence *float64 `json:"confidence"`
		Evidence   string   `json:"evidence"`
	} `json:"values"`
	// Repeats is decoded loosely: models sometimes answer a row value as
	// {"value": "..."} instead of a bare string.
	Repeats map[string][]map[string]any `json:"repeats"`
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
	res.Rows = repeatRowsOf(parsed.Repeats, fields)
	return res, nil
}

// repeatRowsOf keeps only the groups the form declares and coerces every cell
// to text, so a model that answered numbers or objects still yields rows the
// filler can place.
func repeatRowsOf(raw map[string][]map[string]any, fields []docautodom.Field) map[string][]map[string]string {
	if len(raw) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, spec := range repeatGroupSpecs(fields) {
		known[spec.Group] = true
	}
	rows := map[string][]map[string]string{}
	for group, records := range raw {
		if !known[group] {
			continue
		}
		out := make([]map[string]string, 0, len(records))
		for _, record := range records {
			row := make(map[string]string, len(record))
			empty := true
			for key, value := range record {
				text := strings.TrimSpace(coerceCellValue(value))
				row[key] = text
				if text != "" {
					empty = false
				}
			}
			if empty {
				continue
			}
			out = append(out, row)
		}
		rows[group] = out
	}
	if len(rows) == 0 {
		return nil
	}
	return rows
}

// coerceCellValue turns whatever the model wrote for a cell into text.
func coerceCellValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	case map[string]any:
		if inner, ok := typed["value"]; ok {
			return coerceCellValue(inner)
		}
		return ""
	default:
		return fmt.Sprint(typed)
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
