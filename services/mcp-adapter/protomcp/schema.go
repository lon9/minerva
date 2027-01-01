package protomcp

import (
	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// messageSchema builds a JSON Schema object describing md's fields
// (ADR-0035 Decision 2, "入力スキーマの導出"). It follows protobuf's
// canonical JSON mapping - the same mapping protojson.Marshal/Unmarshal
// use - so a value satisfying this schema round-trips through protojson:
// 32-bit integers and floats/doubles are JSON numbers, 64-bit integers are
// JSON strings (protojson's precision-preserving representation), enums are
// JSON strings naming one of the enum's values, and messages nest
// recursively as objects.
func messageSchema(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	fields := md.Fields()
	properties := make(map[string]*jsonschema.Schema, fields.Len())
	var required []string
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		opts := fieldOptionsFor(f)
		if opts.GetHidden() {
			continue
		}
		s := fieldSchema(f)
		if opts.GetDescription() != "" {
			s.Description = opts.GetDescription()
		}
		if opts.GetRequired() {
			required = append(required, string(f.Name()))
		}
		properties[string(f.Name())] = s
	}
	return &jsonschema.Schema{Type: "object", Properties: properties, Required: required}
}

// toolInputSchema is messageSchema plus the destructive tool's confirm_field,
// which is always required: the confirmation step cannot work without it.
func toolInputSchema(md protoreflect.MessageDescriptor, confirmField string) *jsonschema.Schema {
	s := messageSchema(md)
	if confirmField == "" {
		return s
	}
	if _, ok := s.Properties[confirmField]; !ok {
		return s
	}
	for _, r := range s.Required {
		if r == confirmField {
			return s
		}
	}
	s.Required = append(s.Required, confirmField)
	return s
}

// setHiddenField returns the name of a field of msg, at any depth, that is set although
// ToolOptions hide it from MCP, or "".
func setHiddenField(msg protoreflect.Message) string {
	found := ""
	msg.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fieldOptionsFor(f).GetHidden():
			found = string(f.Name())
		case f.IsList() && f.Message() != nil:
			for i := 0; i < v.List().Len() && found == ""; i++ {
				found = setHiddenField(v.List().Get(i).Message())
			}
		case f.IsMap() && f.MapValue().Message() != nil:
			v.Map().Range(func(_ protoreflect.MapKey, e protoreflect.Value) bool {
				found = setHiddenField(e.Message())
				return found == ""
			})
		case !f.IsList() && !f.IsMap() && f.Message() != nil:
			found = setHiddenField(v.Message())
		}
		return found == ""
	})
	return found
}

// missingRequired returns the names in schema.Required that are unset in msg.
func missingRequired(msg protoreflect.Message, schema *jsonschema.Schema) []string {
	var missing []string
	for _, name := range schema.Required {
		f := msg.Descriptor().Fields().ByName(protoreflect.Name(name))
		if f != nil && !msg.Has(f) {
			missing = append(missing, name)
		}
	}
	return missing
}

// fieldSchema builds the schema for a single field, handling proto3's map
// and repeated field representations (ADR-0035 Decision 2:
// "repeated→array、map→additionalPropertiesを持つobject").
func fieldSchema(f protoreflect.FieldDescriptor) *jsonschema.Schema {
	switch {
	case f.IsMap():
		return &jsonschema.Schema{
			Type:                 "object",
			AdditionalProperties: leafSchema(f.MapValue()),
		}
	case f.IsList():
		return &jsonschema.Schema{
			Type:  "array",
			Items: leafSchema(f),
		}
	default:
		return leafSchema(f)
	}
}

// leafSchema builds the schema for f's element type, ignoring any
// repeated/map wrapping (fieldSchema handles that). It is the shared
// converter for a plain scalar/message field, a map's value type, and a
// repeated field's element type.
func leafSchema(f protoreflect.FieldDescriptor) *jsonschema.Schema {
	switch f.Kind() {
	case protoreflect.BoolKind:
		return &jsonschema.Schema{Type: "boolean"}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return &jsonschema.Schema{Type: "integer"}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		// protojson represents 64-bit integers as JSON strings to avoid the
		// precision loss a JSON number would risk; the schema must describe
		// what actually appears on the wire, not proto's in-memory type.
		return &jsonschema.Schema{Type: "string"}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return &jsonschema.Schema{Type: "number"}
	case protoreflect.StringKind:
		return &jsonschema.Schema{Type: "string"}
	case protoreflect.BytesKind:
		return &jsonschema.Schema{Type: "string", ContentEncoding: "base64"}
	case protoreflect.EnumKind:
		return enumSchema(f.Enum())
	case protoreflect.MessageKind, protoreflect.GroupKind:
		if s := wellKnownSchema(f.Message()); s != nil {
			return s
		}
		return messageSchema(f.Message())
	default:
		return &jsonschema.Schema{}
	}
}

// enumSchema lists an enum's value names (protojson's default string
// representation), not their numeric values.
func enumSchema(ed protoreflect.EnumDescriptor) *jsonschema.Schema {
	values := ed.Values()
	enum := make([]any, values.Len())
	for i := 0; i < values.Len(); i++ {
		enum[i] = string(values.Get(i).Name())
	}
	return &jsonschema.Schema{Type: "string", Enum: enum}
}

// wellKnownSchema returns the schema for the well-known messages whose
// canonical JSON form is a string rather than an object, or nil for any other
// message. FieldMask is a comma-separated list of lowerCamelCase paths
// ("scaling.minReplicas,displayName"; protojson rejects snake_case), Timestamp
// is RFC 3339 and Duration is decimal seconds with an "s" suffix.
func wellKnownSchema(md protoreflect.MessageDescriptor) *jsonschema.Schema {
	switch md.FullName() {
	case "google.protobuf.FieldMask":
		return &jsonschema.Schema{Type: "string", Description: "Comma-separated lowerCamelCase field paths, e.g. \"scaling.minReplicas,displayName\"."}
	case "google.protobuf.Timestamp":
		return &jsonschema.Schema{Type: "string", Format: "date-time"}
	case "google.protobuf.Duration":
		return &jsonschema.Schema{Type: "string", Description: "Decimal seconds with an \"s\" suffix, e.g. \"3.5s\"."}
	default:
		return nil
	}
}
