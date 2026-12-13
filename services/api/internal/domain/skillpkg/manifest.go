package skillpkg

import (
	"fmt"
	"regexp"
	"strings"
)

// NamePattern is what a skill name may look like: lowercase letters, digits
// and single hyphens, the same shape the bundled skills use (`interstorm`,
// `interstorm-do`) and the same shape Goose's own loader accepts as a directory
// name. It is also a skill's directory name inside the sandbox, so anything
// else would need escaping.
var NamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// versionPattern accepts a semver-ish version and nothing that could not be
// displayed as-is: "1.0.0", "2.3.1-beta.1", "2024.11".
var versionPattern = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,31}$`)

// DefaultVersion is what a manifest without a `version:` field gets.
const DefaultVersion = "1.0.0"

// Manifest is the parsed frontmatter of a SKILL.md: the fields the catalog
// and the attach dialog need. The body (the actual instructions) is kept
// verbatim in File.Content and never parsed — it is prompt material.
type Manifest struct {
	Name        string
	Description string
	Version     string
}

// ParseManifest validates a SKILL.md and returns its frontmatter.
//
// The format is the one Claude Code, Codex and Goose all use:
//
//	---
//	name: pdf-report
//	description: Build a PDF report from a task's data
//	version: 1.2.0
//	---
//	<body>
//
// Only flat `key: value` pairs are read — `allowed-tools:`, nested maps and
// multi-line values are left to whatever consumes the body, since nothing on
// the Interstorm PRO side interprets them. A missing `version:` falls back to
// 1.0.0; a missing `name:` is an error, because that is the one field the
// sandbox's directory layout and the attach UI are keyed on.
func ParseManifest(content []byte) (*Manifest, error) {
	if len(content) > MaxManifestSize {
		return nil, fmt.Errorf("%w: SKILL.md is larger than %d KiB", ErrManifestInvalid, MaxManifestSize>>10)
	}
	text := strings.ReplaceAll(string(content), "\r\n", "\n")

	fields, body, err := splitFrontmatter(text)
	if err != nil {
		return nil, err
	}

	m := &Manifest{
		Description: strings.TrimSpace(fields["description"]),
		Version:     strings.TrimSpace(fields["version"]),
	}
	name, err := NormalizeName(fields["name"])
	if err != nil {
		return nil, err
	}
	m.Name = name
	if m.Version == "" {
		m.Version = DefaultVersion
	} else if !versionPattern.MatchString(m.Version) {
		return nil, fmt.Errorf("%w: version %q must start with a digit and use only letters, digits, '.', '+' and '-'", ErrManifestInvalid, m.Version)
	}
	if m.Description == "" {
		// A skill written for Goose may carry only `name:` — the runner
		// synthesizes the rest. Fall back to the first non-empty body line so
		// the catalog still has something to show; an empty description is
		// not worth rejecting an otherwise valid skill over.
		m.Description = firstLine(body)
	}
	if len(m.Description) > MaxDescriptionLength {
		m.Description = strings.TrimSpace(m.Description[:MaxDescriptionLength-1]) + "…"
	}
	return m, nil
}

// splitFrontmatter returns the flat key/value pairs of the leading `---`
// block and the remaining body.
func splitFrontmatter(text string) (map[string]string, string, error) {
	trimmed := strings.TrimLeft(text, "\n")
	if !strings.HasPrefix(trimmed, "---") {
		return nil, "", fmt.Errorf("%w: SKILL.md must start with a YAML frontmatter block (--- … ---) declaring at least a name", ErrManifestInvalid)
	}
	rest := strings.TrimPrefix(trimmed, "---")
	rest = strings.TrimPrefix(rest, "\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, "", fmt.Errorf("%w: the frontmatter block is not closed with a second ---", ErrManifestInvalid)
	}
	header, body := rest[:end], strings.TrimPrefix(rest[end+4:], "\n")

	fields := map[string]string{}
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			// A nested or list value ("  - a", "  sub: b") belongs to a key
			// this package does not interpret; ignoring it is correct.
			continue
		}
		fields[strings.ToLower(strings.TrimSpace(key))] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return fields, body, nil
}

// NormalizeName trims, lowercases and hyphenates a name, then validates it.
// A manifest may write `name: PDF Report`; the catalog stores `pdf-report`.
func NormalizeName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.Join(strings.Fields(strings.ReplaceAll(name, "_", " ")), "-")
	name = strings.ReplaceAll(name, "--", "-")
	if name == "" {
		return "", fmt.Errorf("%w: the frontmatter must declare a name", ErrManifestInvalid)
	}
	if len(name) > MaxNameLength {
		return "", fmt.Errorf("%w: the name is longer than %d characters", ErrManifestInvalid, MaxNameLength)
	}
	if !NamePattern.MatchString(name) {
		return "", fmt.Errorf("%w: the name %q may only contain lowercase letters, digits and hyphens", ErrManifestInvalid, raw)
	}
	return name, nil
}

// firstLine returns the first meaningful line of a markdown body, without a
// heading marker.
func firstLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#"))
		if line != "" {
			return line
		}
	}
	return ""
}
