// Package docauto implements the service behind the docauto blocks: form
// management, the parse pipeline (OCR -> extraction -> deterministic rules)
// and filling a template. It composes the format-level helpers from
// platform/docauto and the attachment service's artifact storage.
package docauto

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// DefaultMinConfidence is the per-field confidence below which a value is
// reported as doubtful (warning, not blocking — a human still decides).
const DefaultMinConfidence = 0.6

// Evaluate applies the form's rules and the built-in checks to values.
// confidences may be nil (manual edit, no model opinion): in that case only
// the deterministic rules run. The result is stable-ordered by field so the
// review list does not jump between runs.
func Evaluate(fields []docautodom.Field, rules []docautodom.Rule, values map[string]string, confidences map[string]float64) []docautodom.Issue {
	issues := make([]docautodom.Issue, 0, len(rules)+len(fields)/2)
	seenMissing := map[string]bool{}

	for _, f := range fields {
		if !f.Required {
			continue
		}
		if f.Repeat != "" {
			// A repeating group's value is per row, not one value per document;
			// the pipeline reports a missing group itself.
			continue
		}
		if strings.TrimSpace(values[f.Key]) == "" {
			seenMissing[f.Key] = true
			issues = append(issues, docautodom.Issue{
				Field: f.Key, Code: "missing_required", Severity: docautodom.SeverityBlocking,
				Message: fmt.Sprintf("Обязательное поле «%s» не найдено в документе.", fieldLabel(f)),
			})
		}
	}

	for _, f := range fields {
		if f.Repeat != "" {
			continue
		}
		n, ok := confidences[f.Key]
		if !ok || n < 0 {
			continue
		}
		if n < DefaultMinConfidence && strings.TrimSpace(values[f.Key]) != "" {
			issues = append(issues, docautodom.Issue{
				Field: f.Key, Code: "low_confidence", Severity: docautodom.SeverityWarning,
				Message: fmt.Sprintf("Значение «%s» распознано неуверенно (%d%%), проверьте по скану.", fieldLabel(f), int(n*100)),
			})
		}
	}

	for _, r := range rules {
		issue, ok := evalRule(r, values, seenMissing)
		if ok {
			issues = append(issues, issue)
		}
	}

	sortIssues(issues)
	return issues
}

// sortIssues orders issues by field and code so the review list does not jump
// between runs. Mask issues are merged with the rule issues by the pipeline,
// which is why the ordering lives in its own function.
func sortIssues(issues []docautodom.Issue) {
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].Field != issues[j].Field {
			return issues[i].Field < issues[j].Field
		}
		return issues[i].Code < issues[j].Code
	})
}

// evalRule returns the issue a rule produces, or false when it passes (or
// has nothing to check because the value is empty and the rule is not
// `required` — empty values are the required rule's business).
func evalRule(r docautodom.Rule, values map[string]string, seenMissing map[string]bool) (docautodom.Issue, bool) {
	value := strings.TrimSpace(values[r.Field])
	severity := r.EffectiveSeverity()
	blocking := docautodom.Issue{Field: r.Field, Severity: severity}

	switch r.Kind {
	case docautodom.RuleRequired:
		if value != "" || seenMissing[r.Field] {
			return docautodom.Issue{}, false
		}
		blocking.Code = "missing_required"
		blocking.Message = ruleMessage(r, fmt.Sprintf("Поле «%s» обязательно.", r.Field))
		return blocking, true

	case docautodom.RuleRegex:
		if value == "" {
			return docautodom.Issue{}, false
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil || !re.MatchString(value) {
			blocking.Code = "pattern_mismatch"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Значение поля «%s» не соответствует формату.", r.Field))
			return blocking, true
		}

	case docautodom.RuleRange:
		if value == "" {
			return docautodom.Issue{}, false
		}
		n, err := parseNumber(value)
		if err != nil {
			blocking.Code = "not_a_number"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Поле «%s» должно быть числом.", r.Field))
			return blocking, true
		}
		if (r.Min != nil && n < *r.Min) || (r.Max != nil && n > *r.Max) {
			blocking.Code = "out_of_range"
			blocking.Message = ruleMessage(r, rangeMessage(r))
			return blocking, true
		}

	case docautodom.RuleDate:
		if value == "" {
			return docautodom.Issue{}, false
		}
		if _, ok := parseDate(value, r.Pattern); !ok {
			blocking.Code = "invalid_date"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Поле «%s» не является датой.", r.Field))
			return blocking, true
		}

	case docautodom.RuleEqualsField:
		if value == "" || r.Other == "" {
			return docautodom.Issue{}, false
		}
		other := strings.TrimSpace(values[r.Other])
		if other == "" {
			return docautodom.Issue{}, false
		}
		if normalizeCompare(value) != normalizeCompare(other) {
			blocking.Code = "fields_differ"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Поля «%s» и «%s» не совпадают.", r.Field, r.Other))
			return blocking, true
		}

	case docautodom.RuleIn:
		if value == "" || len(r.Values) == 0 {
			return docautodom.Issue{}, false
		}
		found := false
		for _, allowed := range r.Values {
			if normalizeCompare(allowed) == normalizeCompare(value) {
				found = true
				break
			}
		}
		if !found {
			blocking.Code = "not_allowed"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Значение поля «%s» не входит в список допустимых.", r.Field))
			return blocking, true
		}

	case docautodom.RuleSum:
		if value == "" || r.Other == "" {
			return docautodom.Issue{}, false
		}
		total, err := parseNumber(value)
		if err != nil {
			blocking.Code = "not_a_number"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Итог «%s» должен быть числом.", r.Field))
			return blocking, true
		}
		sum, ok := sumFields(r.Other, values)
		if !ok {
			return docautodom.Issue{}, false
		}
		if diff := total - sum; diff > 0.01 || diff < -0.01 {
			blocking.Code = "sum_mismatch"
			blocking.Message = ruleMessage(r, fmt.Sprintf("Итог «%s» (%s) не совпадает с суммой строк (%s).", r.Field, formatNumber(total), formatNumber(sum)))
			return blocking, true
		}

	case docautodom.RuleLLM:
		// Semantic checks run through the extraction model in a later slice.
		// Reporting the skip as a warning is deliberate: a rule the operator
		// configured must not look passed.
		return docautodom.Issue{
			Field: r.Field, Code: "llm_check_pending", Severity: docautodom.SeverityWarning,
			Message: ruleMessage(r, "Смысловая проверка ещё не подключена к конвейеру и не выполнена."),
		}, true
	}
	return docautodom.Issue{}, false
}

// sumFields adds the numeric values of a comma-separated field list. It
// returns ok=false when any listed value is missing or not a number, so an
// incomplete document never produces a misleading mismatch.
func sumFields(list string, values map[string]string) (float64, bool) {
	var sum float64
	for _, key := range strings.Split(list, ",") {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		n, err := parseNumber(strings.TrimSpace(values[key]))
		if err != nil {
			return 0, false
		}
		sum += n
	}
	return sum, true
}

func parseNumber(s string) (float64, error) {
	clean := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "").Replace(s)
	clean = strings.ReplaceAll(clean, ",", ".")
	return strconv.ParseFloat(clean, 64)
}

var dateLayouts = []string{"02.01.2006", "2006-01-02", "2.1.2006", "02/01/2006", "01/02/2006"}

func parseDate(s, layout string) (string, bool) {
	layouts := dateLayouts
	if layout != "" {
		layouts = append([]string{layout}, dateLayouts...)
	}
	for _, l := range layouts {
		if _, err := time.Parse(l, s); err == nil {
			return s, true
		}
	}
	return "", false
}

func normalizeCompare(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func formatNumber(n float64) string {
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func rangeMessage(r docautodom.Rule) string {
	switch {
	case r.Min != nil && r.Max != nil:
		return fmt.Sprintf("Значение поля «%s» должно быть от %s до %s.", r.Field, formatNumber(*r.Min), formatNumber(*r.Max))
	case r.Min != nil:
		return fmt.Sprintf("Значение поля «%s» должно быть не меньше %s.", r.Field, formatNumber(*r.Min))
	case r.Max != nil:
		return fmt.Sprintf("Значение поля «%s» должно быть не больше %s.", r.Field, formatNumber(*r.Max))
	default:
		return fmt.Sprintf("Значение поля «%s» вне допустимого диапазона.", r.Field)
	}
}

func ruleMessage(r docautodom.Rule, fallback string) string {
	if strings.TrimSpace(r.Message) != "" {
		return r.Message
	}
	return fallback
}

func fieldLabel(f docautodom.Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Key
}
