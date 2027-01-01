package manifest

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"gopkg.in/yaml.v3"

	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

// CheckStructure checks what can be said about a manifest whose values are not
// known yet: the kinds and the names of the fields, not what they hold. A
// template is checked with it before it has its parameter values; Parse is the
// check of a manifest that is to be applied.
func CheckStructure(r io.Reader) error {
	dec := yaml.NewDecoder(r)
	budget := newExpansionBudget()
	var errs []error
	for doc := 1; ; doc++ {
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			break
		}
		if err := budget.spend(&node); err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
			break
		}
		if err := checkDocumentStructure(&node); err != nil {
			errs = append(errs, fmt.Errorf("document %d: %w", doc, err))
		}
	}
	return errors.Join(errs...)
}

func checkDocumentStructure(node *yaml.Node) error {
	if err := refuseDuplicateKeys(node); err != nil {
		return err
	}
	var raw map[string]any
	if err := node.Decode(&raw); err != nil {
		return err
	}
	if raw == nil {
		return nil
	}
	if err := onlyKeys(raw, "document", "apiVersion", "kind", "metadata", "spec", "refs", "release"); err != nil {
		return err
	}
	if v, _ := raw["apiVersion"].(string); v != apiVersionCurrent {
		return fmt.Errorf("apiVersion must be %q, got %q", apiVersionCurrent, v)
	}
	kindName, _ := raw["kind"].(string)
	ks, ok := kinds[Kind(kindName)]
	if !ok {
		return fmt.Errorf("unknown kind %q (supported: %s)", truncateKey(kindName), supportedKinds())
	}
	if err := checkMetadataStructure(raw["metadata"], ks); err != nil {
		return err
	}
	if err := checkSpecStructure(raw["spec"], ks); err != nil {
		return err
	}
	if _, err := parseRefs(raw["refs"], ks); err != nil {
		return err
	}
	return checkReleaseStructure(raw["release"], Kind(kindName))
}

func checkMetadataStructure(v any, ks kindSpec) error {
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("metadata.name is required")
	}
	if err := onlyKeys(m, "metadata", "name", "project", "environment"); err != nil {
		return err
	}
	if name, _ := m["name"].(string); name == "" {
		return errors.New("metadata.name is required")
	}
	if _, set := m["environment"]; set && ks.projectScoped {
		return errors.New("metadata.environment is not allowed: this kind belongs to a Project, not an Environment")
	}
	return nil
}

func checkSpecStructure(v any, ks kindSpec) error {
	if v == nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("spec must be a mapping")
	}
	for key := range m {
		if reason, reserved := ks.reserved[normalizeField(key)]; reserved {
			return fmt.Errorf("spec.%s %s", key, reason)
		}
	}
	return checkFields(m, ks.newSpec().ProtoReflect().Descriptor(), "spec")
}

func checkReleaseStructure(v any, kind Kind) error {
	if v == nil {
		return nil
	}
	if kind != KindApplication {
		return errors.New("release is only allowed for Application")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("release must be a mapping")
	}
	if err := onlyKeys(m, "release", "image", "configRef", "rolloutStrategy", "container"); err != nil {
		return err
	}
	if image, _ := m["image"].(string); image == "" {
		return errors.New("release.image is required")
	}
	for key, desc := range map[string]protoreflect.MessageDescriptor{
		"rolloutStrategy": (&releasev1.RolloutStrategy{}).ProtoReflect().Descriptor(),
		"container":       (&releasev1.Container{}).ProtoReflect().Descriptor(),
	} {
		if err := checkMessage(m[key], desc, "release."+key); err != nil {
			return err
		}
	}
	return nil
}

// checkMessage checks a value standing where a message is.
func checkMessage(v any, desc protoreflect.MessageDescriptor, path string) error {
	// Well-known types have their own JSON forms.
	if v == nil || strings.HasPrefix(string(desc.FullName()), "google.protobuf.") {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be a mapping", path)
	}
	return checkFields(m, desc, path)
}

func checkFields(m map[string]any, desc protoreflect.MessageDescriptor, path string) error {
	fields := desc.Fields()
	for key, v := range m {
		fd := fields.ByJSONName(key)
		if fd == nil {
			fd = fields.ByName(protoreflect.Name(key))
		}
		at := path + "." + truncateKey(key)
		if fd == nil {
			return fmt.Errorf("unknown field %s", at)
		}
		if err := checkField(v, fd, at); err != nil {
			return err
		}
	}
	return nil
}

func checkField(v any, fd protoreflect.FieldDescriptor, path string) error {
	if fd.IsMap() {
		entries, ok := v.(map[string]any)
		if !ok || fd.MapValue().Message() == nil {
			return nil
		}
		for key, entry := range entries {
			if err := checkMessage(entry, fd.MapValue().Message(), path+"."+truncateKey(key)); err != nil {
				return err
			}
		}
		return nil
	}
	if fd.Message() == nil {
		return nil
	}
	if !fd.IsList() {
		return checkMessage(v, fd.Message(), path)
	}
	items, _ := v.([]any)
	for _, item := range items {
		if err := checkMessage(item, fd.Message(), path); err != nil {
			return err
		}
	}
	return nil
}
