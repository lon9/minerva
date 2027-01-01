// Package template expands a registered manifest template (ADR-0179 decision
// 3): parameter values are written into the string values of the parsed YAML,
// so a value can never add a key, an item or a document.
package template

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Type is the type of a parameter.
type Type int

// Parameter types. An Integer or Boolean can only be a whole value.
const (
	String Type = iota + 1
	Integer
	Boolean
)

// Parameter is one declared input of a template. A nil Default means a value
// has to be given.
type Parameter struct {
	Name        string  `json:"name"`
	Type        Type    `json:"type"`
	Description string  `json:"description,omitempty"`
	Default     *string `json:"default,omitempty"`
}

// MaxParameters bounds the parameters of one template.
const MaxParameters = 50

var (
	validName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,62}$`)
	placeholder = regexp.MustCompile(`\$\$\{|\$\{([A-Za-z][A-Za-z0-9_-]{0,62})\}|\$\{`)
)

// Check validates a template without values: its parameters and defaults, its
// YAML and its placeholders. It returns the manifest with the defaults written
// in and a stand-in for every other value, and whether there was none: only then
// are the values in it real ones.
func Check(manifest string, params []Parameter, maxBytes int) (expanded string, complete bool, err error) {
	declared, err := declare(params)
	if err != nil {
		return "", false, err
	}
	// Stand-ins for the values the user gives later.
	values := map[string]string{}
	for name, p := range declared {
		if p.Default == nil {
			values[name] = map[Type]string{String: "x", Integer: "1", Boolean: "false"}[p.Type]
		}
	}
	expanded, err = expand(manifest, declared, values, maxBytes)
	return expanded, len(values) == 0, err
}

// Expand writes values (or the defaults) into manifest and returns the YAML,
// refusing a result larger than maxBytes. The result still has to be validated
// as a manifest. `$${` stands for a literal `${`.
func Expand(manifest string, params []Parameter, values map[string]string, maxBytes int) (string, error) {
	declared, err := declare(params)
	if err != nil {
		return "", err
	}
	return expand(manifest, declared, values, maxBytes)
}

func declare(params []Parameter) (map[string]Parameter, error) {
	if len(params) > MaxParameters {
		return nil, fmt.Errorf("a template has at most %d parameters", MaxParameters)
	}
	out := make(map[string]Parameter, len(params))
	for _, p := range params {
		if !validName.MatchString(p.Name) {
			return nil, fmt.Errorf("parameter name %q is invalid: start with a letter, then letters, digits, _ or -", p.Name)
		}
		if _, dup := out[p.Name]; dup {
			return nil, fmt.Errorf("parameter %q is declared twice", p.Name)
		}
		if p.Type != String && p.Type != Integer && p.Type != Boolean {
			return nil, fmt.Errorf("parameter %q has no type", p.Name)
		}
		if p.Default != nil {
			if err := checkValue(p, *p.Default); err != nil {
				return nil, err
			}
		}
		out[p.Name] = p
	}
	return out, nil
}

func checkValue(p Parameter, v string) error {
	switch p.Type {
	case Integer:
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return fmt.Errorf("parameter %q needs an integer", p.Name)
		}
	case Boolean:
		if v != "true" && v != "false" {
			return fmt.Errorf("parameter %q needs true or false", p.Name)
		}
	}
	return nil
}

type expander struct {
	params map[string]Parameter
	values map[string]string
	left   int // bytes the result may still grow by
	max    int
}

func expand(manifest string, params map[string]Parameter, values map[string]string, maxBytes int) (string, error) {
	resolved := map[string]string{}
	for name, v := range values {
		p, ok := params[name]
		if !ok {
			return "", fmt.Errorf("the template has no parameter %q", name)
		}
		if err := checkValue(p, v); err != nil {
			return "", err
		}
		resolved[name] = v
	}
	for name, p := range params {
		if _, given := resolved[name]; !given && p.Default != nil {
			resolved[name] = *p.Default
		}
	}
	e := &expander{params: params, values: resolved, left: maxBytes - len(manifest), max: maxBytes}
	if e.left < 0 {
		return "", e.tooLarge()
	}

	dec := yaml.NewDecoder(strings.NewReader(manifest))
	var out bytes.Buffer
	// The indentation of nested input can make the output far larger than it, so
	// the encoder is stopped at the limit instead of being measured afterwards.
	enc := yaml.NewEncoder(&cappedWriter{to: &out, max: maxBytes})
	enc.SetIndent(2)
	documents := 0
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid yaml: %w", err)
		}
		if err := refuseProject(&doc); err != nil {
			return "", err
		}
		if err := e.walk(&doc, 0); err != nil {
			return "", err
		}
		if err := enc.Encode(&doc); err != nil {
			return "", e.writeFailed(err)
		}
		documents++
	}
	if documents == 0 {
		return "", errors.New("the template has no document")
	}
	if err := enc.Close(); err != nil {
		return "", e.writeFailed(err)
	}
	return out.String(), nil
}

var errFull = errors.New("output limit reached")

type cappedWriter struct {
	to  *bytes.Buffer
	max int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if w.to.Len()+len(p) > w.max {
		return 0, errFull
	}
	return w.to.Write(p)
}

// writeFailed: the encoder keeps only the message of the writer's error.
func (e *expander) writeFailed(err error) error {
	if strings.Contains(err.Error(), errFull.Error()) {
		return e.tooLarge()
	}
	return fmt.Errorf("write yaml: %w", err)
}

func (e *expander) tooLarge() error {
	return fmt.Errorf("the expanded manifest is larger than %d bytes", e.max)
}

// refuseProject keeps a template from naming a Project: the request's applies.
func refuseProject(doc *yaml.Node) error {
	if len(doc.Content) == 0 {
		return nil
	}
	if meta := field(doc.Content[0], "metadata"); meta != nil && field(meta, "project") != nil {
		return errors.New("a template cannot set metadata.project: it is applied to the Project it is used in")
	}
	return nil
}

func field(m *yaml.Node, key string) *yaml.Node {
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// maxDepth is far above what any manifest needs.
const maxDepth = 50

func (e *expander) walk(n *yaml.Node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("line %d: the template is nested more than %d levels", n.Line, maxDepth)
	}
	// An alias would repeat a substituted value anywhere, a key included.
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return errors.New("a template cannot use an anchor or alias")
	}
	switch n.Kind {
	case yaml.ScalarNode:
		return e.substitute(n)
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if key := n.Content[i]; key.Kind == yaml.AliasNode || key.Anchor != "" {
				return errors.New("a template cannot use an anchor or alias")
			}
			// A merge key could bring in what is refused above, metadata.project included.
			if n.Content[i].ShortTag() == "!!merge" {
				return errors.New("a template cannot use a merge key (<<)")
			}
			if err := e.walk(n.Content[i+1], depth+1); err != nil {
				return err
			}
		}
	default:
		for _, child := range n.Content {
			if err := e.walk(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *expander) substitute(n *yaml.Node) error {
	matches := placeholder.FindAllStringSubmatchIndex(n.Value, -1)
	if matches == nil {
		return nil
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		token := n.Value[m[0]:m[1]]
		b.WriteString(n.Value[last:m[0]])
		last = m[1]
		switch {
		case token == "$${":
			b.WriteString("${")
		case m[2] < 0:
			return fmt.Errorf("line %d: %q is not a placeholder; write $${ for a literal ${", n.Line, n.Value)
		default:
			name := n.Value[m[2]:m[3]]
			p, ok := e.params[name]
			if !ok {
				return fmt.Errorf("line %d: the template has no parameter %q", n.Line, name)
			}
			value, ok := e.values[name]
			if !ok {
				return fmt.Errorf("parameter %q needs a value", name)
			}
			if e.left -= len(value); e.left < 0 {
				return e.tooLarge()
			}
			if p.Type != String {
				if token != n.Value {
					return fmt.Errorf("line %d: parameter %q is not a string, so it has to be the whole value", n.Line, name)
				}
				if p.Type == Integer {
					// Canonical: YAML would read a leading zero as octal.
					parsed, err := strconv.ParseInt(value, 10, 64)
					if err != nil {
						return fmt.Errorf("parameter %q needs an integer", name)
					}
					value = strconv.FormatInt(parsed, 10)
				}
				n.Value, n.Style = value, 0
				n.Tag = map[Type]string{Integer: "!!int", Boolean: "!!bool"}[p.Type]
				return nil
			}
			b.WriteString(value)
		}
	}
	b.WriteString(n.Value[last:])
	// Quoted, so that "true", "123" or "null" stay strings.
	n.Value, n.Tag, n.Style = b.String(), "!!str", yaml.DoubleQuotedStyle
	return nil
}
