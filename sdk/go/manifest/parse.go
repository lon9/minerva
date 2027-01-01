// Package manifest loads and validates declarative apply manifests
// (ADR-0130): multi-document YAML of apiVersion/kind/metadata/spec, where
// spec is checked against the kind's protobuf Create request.
package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Metadata identifies a resource. Project and Environment may be empty in
// the file and supplied (or overridden) by the caller.
type Metadata struct {
	Name        string
	Project     string
	Environment string
}

// Resource is one validated manifest document. Spec is the kind's Create
// request with identity and scope fields left unset.
type Resource struct {
	Kind     Kind
	Metadata Metadata
	Spec     proto.Message
	// Refs names the resources this one points at (key per kind, see
	// kindSpec.refs), instead of ids in spec.
	Refs map[string]string
	// Release is an Application's declared release, nil when none.
	Release *ReleaseSpec
	// Declared holds the spec field paths (snake_case, dotted) the manifest
	// wrote, including zero values such as "false", which the parsed Spec
	// cannot distinguish from "not written". Compare uses it to reset a field.
	Declared map[string]bool
	// Document is the 1-based position in the source, for error messages.
	Document int
}

// Parse reads every document in r. Empty documents are skipped. All invalid
// documents are reported together, each prefixed with its position.
func Parse(r io.Reader) ([]Resource, error) {
	dec := yaml.NewDecoder(r)
	budget := newExpansionBudget()
	var (
		out  []Resource
		errs []error
		seen = map[string]int{}
	)
	for doc := 1; ; doc++ {
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			break // the YAML stream cannot be resynchronized
		}
		var raw map[string]any
		if err := budget.spend(&node); err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			break
		}
		if err := refuseDuplicateKeys(&node); err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			continue
		}
		if err := node.Decode(&raw); err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			continue
		}
		if raw == nil {
			continue
		}
		res, err := parseDocument(raw, doc)
		if err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			continue
		}
		key := identityKey(res)
		if first, dup := seen[key]; dup {
			errs = append(errs, fmt.Errorf("document %d: duplicate %s %q (already declared in document %d)", doc, res.Kind, res.Metadata.Name, first))
			continue
		}
		seen[key] = doc
		out = append(out, res)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

// refuseDuplicateKeys stops at the first one. Node.Decode would instead report
// every pair of them, which a few KB turn into gigabytes of message. Aliases are
// not followed: what they point at is checked where it is written.
func refuseDuplicateKeys(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]bool, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			// The decoder compares keys by kind and value alone: every list or
			// mapping key equals every other. A manifest needs neither, nor an
			// alias as a key.
			if key.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: a key has to be a plain value", key.Line)
			}
			if seen[key.Value] {
				return fmt.Errorf("line %d: key %q is written twice", key.Line, truncateKey(key.Value))
			}
			seen[key.Value] = true
		}
	}
	for _, child := range n.Content {
		if err := refuseDuplicateKeys(child); err != nil {
			return err
		}
	}
	return nil
}

func truncateKey(key string) string {
	const max = 64
	if len(key) <= max {
		return key
	}
	return strings.ToValidUTF8(key[:max], "") + "..."
}

// ApplyEnvironment returns a copy of rs with every Environment-scoped resource
// moved to environment, as a request's override does when it is resolved. It
// refuses resources that the override makes identical. Ordering and references
// go by Metadata, so this has to happen before Order.
func ApplyEnvironment(rs []Resource, environment string) ([]Resource, error) {
	out := slices.Clone(rs)
	if environment == "" {
		return out, nil
	}
	seen := make(map[string]int, len(out))
	for i := range out {
		if !kinds[out[i].Kind].projectScoped {
			out[i].Metadata.Environment = environment
		}
		key := identityKey(out[i])
		if first, dup := seen[key]; dup {
			return nil, fmt.Errorf("document %d: duplicate %s %q in Environment %q (already declared in document %d)", out[i].Document, out[i].Kind, out[i].Metadata.Name, environment, first)
		}
		seen[key] = out[i].Document
	}
	return out, nil
}

func identityKey(r Resource) string {
	ns := kinds[r.Kind].namespace
	if ns == "" {
		ns = string(r.Kind)
	}
	return strings.Join([]string{ns, r.Metadata.Project, r.Metadata.Environment, r.Metadata.Name}, "\x00")
}

func parseDocument(raw map[string]any, doc int) (Resource, error) {
	if err := onlyKeys(raw, "document", "apiVersion", "kind", "metadata", "spec", "refs", "release"); err != nil {
		return Resource{}, err
	}
	if v, _ := raw["apiVersion"].(string); v != apiVersionCurrent {
		return Resource{}, fmt.Errorf("apiVersion must be %q, got %q", apiVersionCurrent, v)
	}
	kindName, _ := raw["kind"].(string)
	if kindName == "" {
		return Resource{}, errors.New("kind is required")
	}
	ks, ok := kinds[Kind(kindName)]
	if !ok {
		return Resource{}, fmt.Errorf("unknown kind %q (supported: %s)", kindName, supportedKinds())
	}

	meta, err := parseMetadata(raw["metadata"], ks)
	if err != nil {
		return Resource{}, err
	}
	spec, err := parseSpec(raw["spec"], ks)
	if err != nil {
		return Resource{}, err
	}
	sortConfigRefs(spec)
	sortPermissionKeys(spec)
	if err := checkRoleKeys(spec); err != nil {
		return Resource{}, err
	}
	refs, err := parseRefs(raw["refs"], ks)
	if err != nil {
		return Resource{}, err
	}
	rel, err := parseRelease(raw["release"], Kind(kindName))
	if err != nil {
		return Resource{}, err
	}
	specMap, _ := raw["spec"].(map[string]any)
	return Resource{Kind: Kind(kindName), Metadata: meta, Spec: spec, Declared: declaredPaths(specMap, spec.ProtoReflect().Descriptor()), Refs: refs, Release: rel, Document: doc}, nil
}

// checkRoleKeys requires a Role to write its keys: an omitted list is not
// compared with the live Role, so the plan could not say what a binding to it
// gives. Keys are printed in plans, so none may hold a control character.
func checkRoleKeys(spec proto.Message) error {
	role, ok := spec.(*iamv1.CreateCustomRoleRequest)
	if !ok {
		return nil
	}
	if len(role.GetPermissionKeys()) == 0 {
		return errors.New("spec.permissionKeys is required")
	}
	if slices.ContainsFunc(role.GetPermissionKeys(), hasControl) {
		return errors.New("spec.permissionKeys holds a control character")
	}
	return nil
}

// hasControl reports a character that could rewrite how a plan is shown.
func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// sortPermissionKeys puts a Role's keys in the order they are compared in: they
// are a set, which the server returns in the order of its catalog.
func sortPermissionKeys(spec proto.Message) {
	if role, ok := spec.(*iamv1.CreateCustomRoleRequest); ok {
		slices.Sort(role.PermissionKeys)
		role.PermissionKeys = slices.Compact(role.PermissionKeys)
	}
}

// sortConfigRefs orders a Config's reference lists by name, the order the server returns them
// in: they are compared element by element, and any other order would write a new revision on
// every apply.
func sortConfigRefs(spec proto.Message) {
	cfg, ok := spec.(*configv1.CreateConfigRevisionRequest)
	if !ok {
		return
	}
	slices.SortStableFunc(cfg.SecretRefs, func(a, b *configv1.SecretRef) int { return strings.Compare(a.GetName(), b.GetName()) })
	slices.SortStableFunc(cfg.DatabaseRefs, func(a, b *configv1.DatabaseRef) int { return strings.Compare(a.GetName(), b.GetName()) })
	slices.SortStableFunc(cfg.KvRefs, func(a, b *configv1.KVRef) int { return strings.Compare(a.GetName(), b.GetName()) })
}

func parseRefs(v any, ks kindSpec) (map[string]string, error) {
	m, ok := v.(map[string]any)
	if !ok && v != nil {
		return nil, errors.New("refs must be a mapping")
	}
	if len(ks.refs) == 0 {
		if len(m) > 0 {
			return nil, errors.New("refs is not allowed for this kind")
		}
		return nil, nil
	}
	allowed := make([]string, 0, len(ks.refs))
	for k := range ks.refs {
		allowed = append(allowed, k)
	}
	sort.Strings(allowed)
	if err := onlyKeys(m, "refs", allowed...); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(m))
	for k, raw := range m {
		s, isString := raw.(string)
		if !isString || s == "" {
			return nil, fmt.Errorf("refs.%s must be a non-empty string", k)
		}
		out[k] = s
	}
	for _, group := range ks.refGroups {
		given := 0
		for _, k := range group {
			if _, set := out[k]; set {
				given++
			}
		}
		if given != 1 {
			return nil, fmt.Errorf("exactly one of refs.%s must be set", strings.Join(group, ", refs."))
		}
	}
	return out, nil
}

func parseMetadata(v any, ks kindSpec) (Metadata, error) {
	m, ok := v.(map[string]any)
	if !ok {
		if v != nil {
			return Metadata{}, errors.New("metadata must be a mapping")
		}
		m = map[string]any{}
	}
	if err := onlyKeys(m, "metadata", "name", "project", "environment"); err != nil {
		return Metadata{}, err
	}
	var meta Metadata
	for _, f := range []struct {
		key string
		dst *string
	}{{"name", &meta.Name}, {"project", &meta.Project}, {"environment", &meta.Environment}} {
		raw, present := m[f.key]
		if !present {
			continue
		}
		s, isString := raw.(string)
		if !isString {
			return Metadata{}, fmt.Errorf("metadata.%s must be a string", f.key)
		}
		*f.dst = s
	}
	if hasControl(meta.Name) || hasControl(meta.Environment) {
		return Metadata{}, errors.New("metadata may not hold control characters")
	}
	if !ks.name.valid(meta.Name) {
		return Metadata{}, fmt.Errorf("metadata.name %q is invalid: %s", meta.Name, describe(ks.name))
	}
	if ks.projectScoped && meta.Environment != "" {
		return Metadata{}, errors.New("metadata.environment is not allowed: this kind belongs to a Project, not an Environment")
	}
	return meta, nil
}

func parseSpec(v any, ks kindSpec) (proto.Message, error) {
	msg := ks.newSpec()
	if v == nil {
		return msg, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("spec must be a mapping")
	}
	for key := range m {
		if reason, reserved := ks.reserved[normalizeField(key)]; reserved {
			return nil, fmt.Errorf("spec.%s %s", key, reason)
		}
	}
	body, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("spec is not representable as JSON: %w", err)
	}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(body, msg); err != nil {
		return nil, fmt.Errorf("spec is invalid: %w", err)
	}
	return msg, nil
}

func onlyKeys(m map[string]any, where string, allowed ...string) error {
	ok := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		ok[a] = true
	}
	var unknown []string
	for k := range m {
		if !ok[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unknown field %s in %s (allowed: %s)", strings.Join(unknown, ", "), where, strings.Join(allowed, ", "))
}

func supportedKinds() string {
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, string(k))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func describe(r nameRule) string {
	switch r.re {
	case dns1035:
		return fmt.Sprintf("must be a DNS-1035 label (lowercase letters, digits, hyphens; starts with a letter) of at most %d characters", r.maxLen)
	case dns1123:
		return fmt.Sprintf("must be a DNS-1123 label of at most %d characters", r.maxLen)
	default:
		return fmt.Sprintf("must be non-empty and at most %d characters", r.maxLen)
	}
}
