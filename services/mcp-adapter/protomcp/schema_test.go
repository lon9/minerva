package protomcp

import (
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp/testdata/testpb"
)

func widgetMessage(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	md := testpb.File_test_proto.Messages().ByName(protoreflect.Name(name))
	if md == nil {
		t.Fatalf("message %q not found in test.proto", name)
	}
	return messageSchema(md)
}

func TestMessageSchema_simpleStringField(t *testing.T) {
	// Arrange & Act
	schema := widgetMessage(t, "GetWidgetRequest")

	// Assert
	if schema.Type != "object" {
		t.Fatalf("Type = %q, want %q", schema.Type, "object")
	}
	got, ok := schema.Properties["widget_id"]
	if !ok {
		t.Fatal("Properties missing \"widget_id\"")
	}
	if got.Type != "string" {
		t.Errorf("widget_id.Type = %q, want %q", got.Type, "string")
	}
}

func TestMessageSchema_scalarTypes(t *testing.T) {
	// Arrange & Act: CreateWidgetRequest exercises every scalar bucket
	// ADR-0035 Decision 2 names (scalar->string/integer/number/boolean).
	schema := widgetMessage(t, "CreateWidgetRequest")

	tests := []struct {
		field    string
		wantType string
	}{
		{"name", "string"},
		{"quantity", "string"}, // int64: protojson represents as a JSON string
		{"price", "number"},    // double
		{"enabled", "boolean"},
	}
	for _, tc := range tests {
		t.Run(tc.field, func(t *testing.T) {
			got, ok := schema.Properties[tc.field]
			if !ok {
				t.Fatalf("Properties missing %q", tc.field)
			}
			if got.Type != tc.wantType {
				t.Errorf("%s.Type = %q, want %q", tc.field, got.Type, tc.wantType)
			}
		})
	}
}

func TestMessageSchema_enumFieldListsValueNames(t *testing.T) {
	// Arrange & Act
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	status, ok := schema.Properties["status"]
	if !ok {
		t.Fatal("Properties missing \"status\"")
	}
	if status.Type != "string" {
		t.Errorf("status.Type = %q, want %q", status.Type, "string")
	}
	want := []string{"STATUS_UNSPECIFIED", "STATUS_ACTIVE", "STATUS_INACTIVE"}
	if len(status.Enum) != len(want) {
		t.Fatalf("status.Enum = %v, want %v", status.Enum, want)
	}
	for i, v := range want {
		if status.Enum[i] != v {
			t.Errorf("status.Enum[%d] = %v, want %v", i, status.Enum[i], v)
		}
	}
}

func TestMessageSchema_repeatedScalarFieldIsArrayOfScalar(t *testing.T) {
	// Arrange & Act
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	tags, ok := schema.Properties["tags"]
	if !ok {
		t.Fatal("Properties missing \"tags\"")
	}
	if tags.Type != "array" {
		t.Fatalf("tags.Type = %q, want %q", tags.Type, "array")
	}
	if tags.Items == nil || tags.Items.Type != "string" {
		t.Errorf("tags.Items = %+v, want Type=string", tags.Items)
	}
}

func TestMessageSchema_repeatedMessageFieldIsArrayOfNestedObject(t *testing.T) {
	// Arrange & Act: ADR-0035 Decision 2 "message→ネストしたobject" combined
	// with "repeated→array" for a repeated message field.
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	labels, ok := schema.Properties["labels"]
	if !ok {
		t.Fatal("Properties missing \"labels\"")
	}
	if labels.Type != "array" {
		t.Fatalf("labels.Type = %q, want %q", labels.Type, "array")
	}
	if labels.Items == nil || labels.Items.Type != "object" {
		t.Fatalf("labels.Items = %+v, want Type=object", labels.Items)
	}
	key, ok := labels.Items.Properties["key"]
	if !ok || key.Type != "string" {
		t.Errorf("labels.Items.Properties[key] = %+v, want Type=string", key)
	}
	value, ok := labels.Items.Properties["value"]
	if !ok || value.Type != "string" {
		t.Errorf("labels.Items.Properties[value] = %+v, want Type=string", value)
	}
}

func TestMessageSchema_mapFieldIsObjectWithAdditionalProperties(t *testing.T) {
	// Arrange & Act: ADR-0035 Decision 2 "map→additionalPropertiesを持つ
	// object".
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	annotations, ok := schema.Properties["annotations"]
	if !ok {
		t.Fatal("Properties missing \"annotations\"")
	}
	if annotations.Type != "object" {
		t.Fatalf("annotations.Type = %q, want %q", annotations.Type, "object")
	}
	if annotations.AdditionalProperties == nil || annotations.AdditionalProperties.Type != "string" {
		t.Errorf("annotations.AdditionalProperties = %+v, want Type=string", annotations.AdditionalProperties)
	}
}

func TestMessageSchema_fieldWithDescriptionOptionPopulatesPropertyDescription(t *testing.T) {
	// Arrange & Act: GetWidgetRequest.widget_id carries
	// (paas.mcp.v1.field).description in the fixture proto.
	schema := widgetMessage(t, "GetWidgetRequest")

	// Assert
	widgetID, ok := schema.Properties["widget_id"]
	if !ok {
		t.Fatal("Properties missing \"widget_id\"")
	}
	const want = "The id of the widget to fetch."
	if widgetID.Description != want {
		t.Errorf("widget_id.Description = %q, want %q", widgetID.Description, want)
	}
}

func TestMessageSchema_fieldWithoutDescriptionOptionLeavesPropertyDescriptionEmpty(t *testing.T) {
	// Arrange & Act: CreateWidgetRequest.quantity carries no
	// (paas.mcp.v1.field) option at all - the extension is opt-in per field,
	// so this must not error or fall back to any placeholder text.
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	quantity, ok := schema.Properties["quantity"]
	if !ok {
		t.Fatal("Properties missing \"quantity\"")
	}
	if quantity.Description != "" {
		t.Errorf("quantity.Description = %q, want empty", quantity.Description)
	}
}

func TestMessageSchema_repeatedFieldDescriptionAttachesToArraySchemaNotItems(t *testing.T) {
	// Arrange & Act: CreateWidgetRequest.tags is `repeated string` with a
	// description - it describes the field (the array) as a whole, not each
	// individual string element.
	schema := widgetMessage(t, "CreateWidgetRequest")

	// Assert
	tags, ok := schema.Properties["tags"]
	if !ok {
		t.Fatal("Properties missing \"tags\"")
	}
	const want = "Free-form labels applied to the widget."
	if tags.Description != want {
		t.Errorf("tags.Description = %q, want %q", tags.Description, want)
	}
	if tags.Items != nil && tags.Items.Description != "" {
		t.Errorf("tags.Items.Description = %q, want empty (description belongs on the array, not its elements)", tags.Items.Description)
	}
}

func TestMessageSchema_messageWithNoFieldsIsEmptyObject(t *testing.T) {
	// Arrange & Act
	schema := widgetMessage(t, "DeleteWidgetResponse")

	// Assert
	if schema.Type != "object" {
		t.Fatalf("Type = %q, want %q", schema.Type, "object")
	}
	if len(schema.Properties) != 0 {
		t.Errorf("Properties = %v, want empty", schema.Properties)
	}
}

func TestMessageSchema_requiredListsFieldsMarkedRequired(t *testing.T) {
	// Arrange & Act
	get := widgetMessage(t, "GetWidgetRequest")
	create := widgetMessage(t, "CreateWidgetRequest")
	del := widgetMessage(t, "DeleteWidgetRequest")

	// Assert
	if got, want := get.Required, []string{"widget_id"}; !equalStrings(got, want) {
		t.Errorf("GetWidgetRequest.Required = %v, want %v", got, want)
	}
	if got, want := create.Required, []string{"name"}; !equalStrings(got, want) {
		t.Errorf("CreateWidgetRequest.Required = %v, want %v", got, want)
	}
	if len(del.Required) != 0 {
		t.Errorf("DeleteWidgetRequest.Required = %v, want none (no field is marked)", del.Required)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
