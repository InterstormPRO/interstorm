package docauto

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// The three mask placeholders. Everything else in a mask is a literal, so a
// mask reads like the value it describes: "@ ### @@ ###" is a Russian car
// plate, "RU-####" a fixed prefix and four digits.
const (
	maskDigit    = '#'
	maskCyrillic = '@'
	maskLatin    = '&'
)

// maskPlan is a parsed mask: the literal skeleton and the rune kinds the
// skeleton's placeholders expect, in order.
type maskPlan struct {
	runes []rune
	kinds []rune
}

// parseMask splits a mask into its skeleton and its slots.
func parseMask(mask string) maskPlan {
	plan := maskPlan{runes: []rune(mask)}
	for _, r := range plan.runes {
		switch r {
		case maskDigit, maskCyrillic, maskLatin:
			plan.kinds = append(plan.kinds, r)
		}
	}
	return plan
}

// latinToCyrillic folds the Latin letters that Russian documents and OCR
// engines routinely swap for Cyrillic ones.
var latinToCyrillic = map[rune]rune{
	'A': 'А', 'B': 'В', 'C': 'С', 'E': 'Е', 'H': 'Н', 'K': 'К',
	'M': 'М', 'O': 'О', 'P': 'Р', 'T': 'Т', 'X': 'Х', 'Y': 'У',
}

// cyrillicToLatin is the inverse fold, used by the '&' slot.
var cyrillicToLatin = func() map[rune]rune {
	out := make(map[rune]rune, len(latinToCyrillic))
	for latin, cyrillic := range latinToCyrillic {
		out[cyrillic] = latin
	}
	return out
}()

// foldSlot reports whether r can fill a slot of the given kind and returns the
// character in the slot's own alphabet.
func foldSlot(kind, r rune) (rune, bool) {
	switch kind {
	case maskDigit:
		if r >= '0' && r <= '9' {
			return r, true
		}
	case maskCyrillic:
		if folded, ok := latinToCyrillic[unicode.ToUpper(r)]; ok {
			return folded, true
		}
		if unicode.Is(unicode.Cyrillic, r) {
			return unicode.ToUpper(r), true
		}
	case maskLatin:
		if folded, ok := cyrillicToLatin[unicode.ToUpper(r)]; ok {
			return folded, true
		}
		if r < unicode.MaxASCII && unicode.IsLetter(r) {
			return unicode.ToUpper(r), true
		}
	}
	return 0, false
}

// NormalizeMask re-formats raw to the mask's skeleton: every slot takes the
// next value character that fits it, separators and noise are dropped, and the
// skeleton's own separators are written back. ok is false when raw does not
// carry a character for every slot.
func NormalizeMask(mask, raw string) (string, bool) {
	plan := parseMask(mask)
	if len(plan.kinds) == 0 {
		return strings.TrimSpace(raw), true
	}
	picked := make([]rune, 0, len(plan.kinds))
	slot := 0
	for _, r := range raw {
		if slot >= len(plan.kinds) {
			break
		}
		got, ok := foldSlot(plan.kinds[slot], r)
		if !ok {
			continue
		}
		picked = append(picked, got)
		slot++
	}
	if slot < len(plan.kinds) {
		return "", false
	}
	out := make([]rune, 0, len(plan.runes))
	next := 0
	for _, r := range plan.runes {
		switch r {
		case maskDigit, maskCyrillic, maskLatin:
			out = append(out, picked[next])
			next++
		default:
			out = append(out, r)
		}
	}
	return string(out), true
}

// isSoftLiteral reports whether a mask character is a separator: whitespace or
// punctuation that a scan may omit, replace with another separator or pad. The
// placeholders are themselves punctuation (# and @) or a symbol (&), so they
// have to be excluded explicitly.
func isSoftLiteral(r rune) bool {
	switch r {
	case maskDigit, maskCyrillic, maskLatin:
		return false
	}
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// maskSearchRegexp builds the pattern that finds a masked value in recognised
// text. Placeholders become character classes, separators become optional and
// the scan may use any separator it likes, so "А111АА777", "А 111 АА 777" and
// "А-111-АА-777" all match the same mask.
func maskSearchRegexp(mask string) (*regexp.Regexp, error) {
	plan := parseMask(mask)
	if len(plan.kinds) == 0 {
		return nil, fmt.Errorf("mask %q has no placeholders (#, @ or &)", mask)
	}
	var b strings.Builder
	b.WriteString(`(?i)`)
	pendingSoft := false
	for _, r := range plan.runes {
		if isSoftLiteral(r) {
			pendingSoft = true
			continue
		}
		if pendingSoft {
			b.WriteString(`[\s\p{P}\p{S}]*`)
			pendingSoft = false
		}
		switch r {
		case maskDigit:
			b.WriteString(`[0-9]`)
		case maskCyrillic:
			b.WriteString(`[a-zа-яё]`)
		case maskLatin:
			b.WriteString(`[a-z]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	return regexp.Compile(b.String())
}

// fieldSearch returns the pattern a field is found with: its own Search regex
// when it has one, otherwise the one derived from its mask. A field with
// neither has no deterministic source.
func fieldSearch(f docautodom.Field) (*regexp.Regexp, error) {
	if search := strings.TrimSpace(f.Search); search != "" {
		return regexp.Compile(search)
	}
	if f.Mask != "" {
		return maskSearchRegexp(f.Mask)
	}
	return nil, nil
}

// normalizeFieldValue applies the field's mask, if it has one. A value without
// a mask is only trimmed.
func normalizeFieldValue(f docautodom.Field, raw string) (string, bool) {
	if f.Mask == "" {
		return strings.TrimSpace(raw), true
	}
	return NormalizeMask(f.Mask, raw)
}

// matchValue returns the text a pattern matched, preferring its first capture
// group so a search can anchor on a label ("Номер: (\S+)") and keep only the
// interesting part.
func matchValue(re *regexp.Regexp, text string) (string, bool) {
	loc := re.FindStringSubmatchIndex(text)
	if loc == nil {
		return "", false
	}
	start, end := loc[0], loc[1]
	if len(loc) >= 4 && loc[2] >= 0 {
		start, end = loc[2], loc[3]
	}
	return text[start:end], true
}

// ruleHit is one field resolved from the recognised text without a model.
type ruleHit struct {
	Value    string
	Evidence string
}

// extractByRules resolves every field that carries a mask or a search pattern.
// Fields whose pattern does not match are left out, so the caller can hand
// exactly those to the model.
func extractByRules(fields []docautodom.Field, text string) map[string]ruleHit {
	hits := make(map[string]ruleHit, len(fields))
	if strings.TrimSpace(text) == "" {
		return hits
	}
	for _, f := range fields {
		if !f.Deterministic() {
			continue
		}
		re, err := fieldSearch(f)
		if err != nil || re == nil {
			continue
		}
		raw, ok := matchValue(re, text)
		if !ok {
			continue
		}
		value, ok := normalizeFieldValue(f, raw)
		if !ok || value == "" {
			continue
		}
		hits[f.Key] = ruleHit{Value: value, Evidence: truncateRunes(strings.TrimSpace(raw), 200)}
	}
	return hits
}

// normalizeValues applies masks to a complete value set (after extraction or a
// manual correction) and reports the fields whose mask the value cannot
// satisfy. A failing value is kept as it was typed — the issue names the mask,
// a human decides.
func normalizeValues(fields []docautodom.Field, values map[string]string) (map[string]string, []docautodom.Issue) {
	out := make(map[string]string, len(values))
	for k, v := range values {
		out[k] = v
	}
	var issues []docautodom.Issue
	for _, f := range fields {
		if f.Mask == "" {
			continue
		}
		raw := strings.TrimSpace(out[f.Key])
		if raw == "" {
			continue
		}
		normalized, ok := NormalizeMask(f.Mask, raw)
		if !ok {
			issues = append(issues, docautodom.Issue{
				Field: f.Key, Code: "mask_mismatch", Severity: docautodom.SeverityBlocking,
				Message: fmt.Sprintf("Значение «%s» не соответствует формату «%s».", fieldLabel(f), f.Mask),
			})
			continue
		}
		out[f.Key] = normalized
	}
	return out, issues
}

// missingFields returns the fields no rule hit resolved, in form order.
func missingFields(fields []docautodom.Field, hits map[string]ruleHit) []docautodom.Field {
	out := make([]docautodom.Field, 0, len(fields))
	for _, f := range fields {
		if _, ok := hits[f.Key]; ok {
			continue
		}
		out = append(out, f)
	}
	return out
}
