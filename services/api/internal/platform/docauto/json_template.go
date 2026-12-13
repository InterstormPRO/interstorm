// JSON template support for document automation.
//
// A json form's uploaded document is kept as a *structure*: the output has to
// repeat the file's keys, nesting and — importantly — their order, because the
// receiving system compares the file with its own layout. A plain
// map[string]any would lose the order and turn every array into a guess, so the
// template is parsed into an ordered tree here and encoded back from that tree.
//
// Paths name a node inside the tree:
//
//	invoice.number        the number key of the root object
//	items[].price         the price of every element of the items array
//	lines[].totals.net    nesting inside an array element
//
// A field whose Path ends in [] belongs to a repeating group; the filler clones
// the array's first element once per row.
package docauto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// ErrJSONTemplate marks a template or a path that cannot be used. Callers wrap
// it into their own invalid-input error.
var ErrJSONTemplate = errors.New("invalid json template")

// JSONKind is what a node holds.
type JSONKind string

// Node kinds.
const (
	JSONObject JSONKind = "object"
	JSONArray  JSONKind = "array"
	JSONString JSONKind = "string"
	JSONNumber JSONKind = "number"
	JSONBool   JSONKind = "bool"
	JSONNull   JSONKind = "null"
)

// JSONNode is one node of the template tree.
type JSONNode struct {
	Kind JSONKind
	// Value is the scalar as it was written: the text of a string, the literal
	// of a number or bool, and "" for null. Keeping the literal means a filled
	// template never changes an untouched number's spelling (1.50 stays 1.50).
	Value string
	// Fields keeps an object's members in document order.
	Fields []*JSONField
	// Items are an array's elements. An array with one object element is the
	// prototype a repeat clones.
	Items []*JSONNode
}

// JSONField is one member of an object.
type JSONField struct {
	Key  string
	Node *JSONNode
}

// JSONTemplate is a parsed uploaded structure.
type JSONTemplate struct {
	Root *JSONNode
	// Paths lists every leaf path in document order, which is what the markup
	// editor offers as clickable targets.
	Paths []JSONLeaf
}

// JSONLeaf is one scalar of the template and the path that names it.
type JSONLeaf struct {
	Path  string
	Kind  JSONKind
	Value string
}

// ParseJSONTemplate parses an uploaded JSON document into an ordered tree. The
// root has to be an object or an array: a bare scalar is not a document.
func ParseJSONTemplate(data []byte) (*JSONTemplate, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	root, err := decodeJSONNode(decoder)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrJSONTemplate, err)
	}
	if _, err := decoder.Token(); err == nil {
		return nil, fmt.Errorf("%w: trailing data after the document", ErrJSONTemplate)
	}
	if root.Kind != JSONObject && root.Kind != JSONArray {
		return nil, fmt.Errorf("%w: the document must be an object or an array", ErrJSONTemplate)
	}
	template := &JSONTemplate{Root: root}
	template.collectPaths()
	return template, nil
}

// decodeJSONNode reads one value, keeping object member order.
func decodeJSONNode(decoder *json.Decoder) (*JSONNode, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	return decodeJSONFrom(decoder, token)
}

func decodeJSONFrom(decoder *json.Decoder, token json.Token) (*JSONNode, error) {
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			node := &JSONNode{Kind: JSONObject}
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return nil, fmt.Errorf("object key is not a string")
				}
				child, err := decodeJSONNode(decoder)
				if err != nil {
					return nil, err
				}
				node.Fields = append(node.Fields, &JSONField{Key: key, Node: child})
			}
			if _, err := decoder.Token(); err != nil {
				return nil, err
			}
			return node, nil
		case '[':
			node := &JSONNode{Kind: JSONArray}
			for decoder.More() {
				child, err := decodeJSONNode(decoder)
				if err != nil {
					return nil, err
				}
				node.Items = append(node.Items, child)
			}
			if _, err := decoder.Token(); err != nil {
				return nil, err
			}
			return node, nil
		default:
			return nil, fmt.Errorf("unexpected delimiter %q", value)
		}
	case string:
		return &JSONNode{Kind: JSONString, Value: value}, nil
	case json.Number:
		return &JSONNode{Kind: JSONNumber, Value: value.String()}, nil
	case bool:
		return &JSONNode{Kind: JSONBool, Value: strconv.FormatBool(value)}, nil
	case nil:
		return &JSONNode{Kind: JSONNull}, nil
	default:
		return nil, fmt.Errorf("unsupported value %v", value)
	}
}

// collectPaths walks the tree and records every leaf path.
func (t *JSONTemplate) collectPaths() {
	t.Paths = t.Paths[:0]
	collectJSONPaths(t.Root, "", func(path string, node *JSONNode) {
		t.Paths = append(t.Paths, JSONLeaf{Path: path, Kind: node.Kind, Value: node.Value})
	})
}

func collectJSONPaths(node *JSONNode, path string, visit func(string, *JSONNode)) {
	switch node.Kind {
	case JSONObject:
		for _, field := range node.Fields {
			child := joinJSONPath(path, field.Key)
			if isScalarJSON(field.Node) {
				visit(child, field.Node)
				continue
			}
			collectJSONPaths(field.Node, child, visit)
		}
	case JSONArray:
		element := path + "[]"
		for _, item := range node.Items {
			if isScalarJSON(item) {
				visit(element, item)
				continue
			}
			collectJSONPaths(item, element, visit)
		}
	default:
		if path != "" {
			visit(path, node)
		}
	}
}

func isScalarJSON(node *JSONNode) bool {
	return node.Kind != JSONObject && node.Kind != JSONArray
}

func joinJSONPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

// ValidateJSONPath checks a path's syntax: dot-separated names, each optionally
// marked as an array element with a trailing []. Empty is not a valid path — a
// field without a path is simply not bound, and the caller checks that.
func ValidateJSONPath(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("%w: empty path", ErrJSONTemplate)
	}
	if strings.TrimSpace(path) != path {
		return fmt.Errorf("%w: path %q has surrounding spaces", ErrJSONTemplate, path)
	}
	for _, segment := range strings.Split(path, ".") {
		name := strings.TrimSuffix(segment, "[]")
		if name == "" {
			return fmt.Errorf("%w: path %q has an empty segment", ErrJSONTemplate, path)
		}
		if strings.ContainsAny(name, "[]") {
			return fmt.Errorf("%w: path %q has a misplaced []", ErrJSONTemplate, path)
		}
		for _, r := range name {
			if unicode.IsSpace(r) {
				return fmt.Errorf("%w: path %q contains a space", ErrJSONTemplate, path)
			}
		}
	}
	return nil
}

// lookup walks the tree to the node a path names. In an array it always
// descends into the first element: the markup editor binds a repeat's fields
// once, and the filler clones that element per row.
func (t *JSONTemplate) lookup(path string) (*JSONNode, error) {
	return lookupIn(t.Root, path)
}

// lookupIn walks from an arbitrary root, which is what filling a cloned output
// needs: the template itself is never mutated.
func lookupIn(root *JSONNode, path string) (*JSONNode, error) {
	if err := ValidateJSONPath(path); err != nil {
		return nil, err
	}
	node := root
	for _, segment := range strings.Split(path, ".") {
		isArray := strings.HasSuffix(segment, "[]")
		key := strings.TrimSuffix(segment, "[]")
		switch node.Kind {
		case JSONObject:
			next := node.field(key)
			if next == nil {
				return nil, fmt.Errorf("%w: path %q has no key %q", ErrJSONTemplate, path, key)
			}
			node = next
		case JSONArray:
			if !isArray {
				return nil, fmt.Errorf("%w: path %q does not say which element", ErrJSONTemplate, path)
			}
			if len(node.Items) == 0 {
				return nil, fmt.Errorf("%w: array on path %q has no element to bind", ErrJSONTemplate, path)
			}
			node = node.Items[0]
			if node.Kind != JSONObject {
				return nil, fmt.Errorf("%w: path %q expects an object element", ErrJSONTemplate, path)
			}
			// The segment named the element itself, so the key applies inside
			// it: fall through to the object branch for the same key.
			next := node.field(key)
			if next == nil {
				return nil, fmt.Errorf("%w: path %q has no key %q", ErrJSONTemplate, path, key)
			}
			node = next
		default:
			return nil, fmt.Errorf("%w: path %q runs into a value", ErrJSONTemplate, path)
		}
	}
	return node, nil
}

// field returns an object's member by key.
func (n *JSONNode) field(key string) *JSONNode {
	for _, f := range n.Fields {
		if f.Key == key {
			return f.Node
		}
	}
	return nil
}

// ListPaths returns the template's leaf paths in document order.
func (t *JSONTemplate) ListPaths() []JSONLeaf {
	return t.Paths
}

// HasPath reports whether the template contains a leaf for the path.
func (t *JSONTemplate) HasPath(path string) bool {
	for _, leaf := range t.Paths {
		if leaf.Path == path {
			return true
		}
	}
	return false
}

// Bind writes a value into the node a path names, keeping the node's type:
// a number stays a number, a bool stays a bool, everything else becomes a
// string. An empty value is written as "" rather than dropped, so the output
// keeps the template's shape and the receiver sees a blank field instead of a
// missing key.
func (t *JSONTemplate) Bind(path, value string) error {
	return bindIn(t.Root, path, value)
}

// bindIn writes a value into a tree, keeping the node's type.
func bindIn(root *JSONNode, path, value string) error {
	node, err := lookupIn(root, path)
	if err != nil {
		return err
	}
	if !isScalarJSON(node) {
		return fmt.Errorf("%w: path %q names a container, not a value", ErrJSONTemplate, path)
	}
	switch node.Kind {
	case JSONNumber:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			node.Kind = JSONNull
			node.Value = ""
			return nil
		}
		if _, err := strconv.ParseFloat(trimmed, 64); err != nil {
			// A value the template expected as a number but the scan read as
			// text stays text: losing it would be worse than the type drift.
			node.Kind = JSONString
			node.Value = value
			return nil
		}
		node.Value = trimmed
	case JSONBool:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "1", "да", "yes":
			node.Value = "true"
		case "false", "0", "нет", "no":
			node.Value = "false"
		default:
			node.Kind = JSONString
			node.Value = value
		}
	case JSONNull:
		node.Kind = JSONString
		node.Value = value
	default:
		node.Kind = JSONString
		node.Value = value
	}
	return nil
}

// Encode renders the tree back to JSON with the template's key order.
func (t *JSONTemplate) Encode() ([]byte, error) {
	var buf bytes.Buffer
	encodeJSONNode(&buf, t.Root, 0)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func encodeJSONNode(buf *bytes.Buffer, node *JSONNode, depth int) {
	switch node.Kind {
	case JSONObject:
		if len(node.Fields) == 0 {
			buf.WriteString("{}")
			return
		}
		buf.WriteString("{\n")
		for i, field := range node.Fields {
			writeJSONIndent(buf, depth+1)
			encoded, _ := json.Marshal(field.Key)
			buf.Write(encoded)
			buf.WriteString(": ")
			encodeJSONNode(buf, field.Node, depth+1)
			if i < len(node.Fields)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		writeJSONIndent(buf, depth)
		buf.WriteByte('}')
	case JSONArray:
		if len(node.Items) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, item := range node.Items {
			writeJSONIndent(buf, depth+1)
			encodeJSONNode(buf, item, depth+1)
			if i < len(node.Items)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		writeJSONIndent(buf, depth)
		buf.WriteByte(']')
	case JSONString:
		encoded, _ := json.Marshal(node.Value)
		buf.Write(encoded)
	case JSONNumber, JSONBool:
		buf.WriteString(node.Value)
	case JSONNull:
		buf.WriteString("null")
	}
}

func writeJSONIndent(buf *bytes.Buffer, depth int) {
	for i := 0; i < depth; i++ {
		buf.WriteString("  ")
	}
}

// Clone deep-copies a node so a filled output never mutates the template.
func (n *JSONNode) Clone() *JSONNode {
	if n == nil {
		return nil
	}
	out := &JSONNode{Kind: n.Kind, Value: n.Value}
	for _, field := range n.Fields {
		out.Fields = append(out.Fields, &JSONField{Key: field.Key, Node: field.Node.Clone()})
	}
	for _, item := range n.Items {
		out.Items = append(out.Items, item.Clone())
	}
	return out
}

// --- filling ------------------------------------------------------------------

// BuildFromTemplate renders a json form's output from the structure the user
// uploaded: keys, nesting and order are the template's, repeat groups get one
// element per extracted record, and a bound field lands on its path instead of
// becoming another top-level key.
//
// Fields without a path are not written: the template is the contract with the
// receiving system, so an unbound field must not invent a key the template does
// not have.
func BuildFromTemplate(data []byte, fields []docautodom.Field, values map[string]string, repeats map[string][]map[string]string) ([]byte, error) {
	template, err := ParseJSONTemplate(data)
	if err != nil {
		return nil, err
	}
	root := template.Root.Clone()
	for group, path := range RepeatPaths(fields) {
		if err := expandRepeat(root, group, path, fields, repeats[group]); err != nil {
			return nil, err
		}
	}
	for _, f := range fields {
		if f.Path == "" || f.Repeat != "" {
			continue
		}
		value, ok := values[f.Key]
		if !ok {
			continue
		}
		if err := bindIn(root, f.Path, value); err != nil {
			return nil, err
		}
	}
	return encodeJSONRoot(root)
}

// RepeatPaths maps a repeat group's name to the array path its fields live
// under. A field's path is enough to find it: "items[].price" says the group
// repeats the items array, and every field with the same group must agree.
func RepeatPaths(fields []docautodom.Field) map[string]string {
	paths := map[string]string{}
	for _, f := range fields {
		if f.Repeat == "" || f.Path == "" {
			continue
		}
		if group := JSONGroupPath(f.Path); group != "" {
			if _, ok := paths[f.Repeat]; !ok {
				paths[f.Repeat] = group
			}
		}
	}
	return paths
}

// JSONGroupPath is the array part of a field path: "items[].price" belongs to
// the group at "items[]", "lines[].totals.net" to "lines[]", and a path with no
// array segment belongs to no repeat group. The domain owns the rule, because
// the groups themselves are derived from these paths.
func JSONGroupPath(path string) string {
	return docautodom.RepeatGroupPath(path)
}

// expandRepeat replaces a repeating group's array with one element per record.
// With no records the array becomes empty: an unfilled template row must not
// survive into the output as a row of placeholders.
func expandRepeat(root *JSONNode, group, groupPath string, fields []docautodom.Field, records []map[string]string) error {
	node, err := lookupIn(root, groupPath)
	if err != nil {
		return err
	}
	if node.Kind != JSONArray {
		return nil
	}
	var proto *JSONNode
	if len(node.Items) > 0 {
		proto = node.Items[0].Clone()
	} else {
		proto = &JSONNode{Kind: JSONObject}
		for _, f := range fields {
			if f.Repeat != group || f.Path == "" {
				continue
			}
			key := relativeJSONPath(f.Path, groupPath)
			if key == "" || strings.Contains(key, ".") {
				// Only a direct member can be invented: nested structure has to
				// come from the template, otherwise the output shape is a guess.
				continue
			}
			if proto.field(key) == nil {
				proto.Fields = append(proto.Fields, &JSONField{Key: key, Node: &JSONNode{Kind: JSONString}})
			}
		}
	}
	items := make([]*JSONNode, 0, len(records))
	for _, record := range records {
		element := proto.Clone()
		for _, f := range fields {
			if f.Repeat != group || f.Path == "" {
				continue
			}
			key := relativeJSONPath(f.Path, groupPath)
			if key == "" {
				continue
			}
			value, ok := record[f.Key]
			if !ok {
				continue
			}
			if err := bindIn(element, key, value); err != nil {
				return err
			}
		}
		items = append(items, element)
	}
	node.Items = items
	return nil
}

// relativeJSONPath strips the group's array prefix from a field path.
func relativeJSONPath(path, groupPath string) string {
	if path == groupPath {
		return ""
	}
	if strings.HasPrefix(path, groupPath+".") {
		return strings.TrimPrefix(path, groupPath+".")
	}
	return ""
}

// encodeJSONRoot renders a tree with the template's key order.
func encodeJSONRoot(root *JSONNode) ([]byte, error) {
	var buf bytes.Buffer
	encodeJSONNode(&buf, root, 0)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// MissingJSONPaths lists the fields whose bound path is not a leaf of the
// template. Publishing a form with such a field would drop the value silently,
// which is what the editor warns about before a version is frozen — the same
// diagnostic MissingTokens gives for docx/xlsx.
func MissingJSONPaths(data []byte, fields []docautodom.Field) ([]string, error) {
	template, err := ParseJSONTemplate(data)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, f := range fields {
		if f.Path == "" {
			continue
		}
		if isRepeatArrayPath(f.Path) {
			// A repeat field may name the array's element, which is not a leaf:
			// the array itself is what the template has to provide.
			group := JSONGroupPath(f.Path)
			if group != "" && template.HasPath(group) {
				continue
			}
		}
		if !template.HasPath(f.Path) {
			missing = append(missing, f.Key)
		}
	}
	return missing, nil
}

// isRepeatArrayPath reports whether a path names a whole array element.
func isRepeatArrayPath(path string) bool {
	return strings.HasSuffix(path, "[]")
}
