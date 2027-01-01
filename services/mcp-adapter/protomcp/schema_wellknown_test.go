package protomcp

import (
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// wellKnownMessage builds a message with one field per well-known type whose
// protojson form is a JSON string, not an object.
func wellKnownMessage(t *testing.T) protoreflect.MessageDescriptor {
	t.Helper()
	field := func(name, typeName string, num int32) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name:     new(name),
			Number:   new(num),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
			TypeName: new(typeName),
			JsonName: new(name),
		}
	}
	fdp := &descriptorpb.FileDescriptorProto{
		Name:       new("wellknown_test.proto"),
		Package:    new("wk"),
		Syntax:     new("proto3"),
		Dependency: []string{"google/protobuf/field_mask.proto", "google/protobuf/timestamp.proto", "google/protobuf/duration.proto"},
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: new("Req"),
			Field: []*descriptorpb.FieldDescriptorProto{
				field("update_mask", ".google.protobuf.FieldMask", 1),
				field("when", ".google.protobuf.Timestamp", 2),
				field("ttl", ".google.protobuf.Duration", 3),
			},
		}},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("NewFile: %v", err)
	}
	return fd.Messages().ByName("Req")
}

var _ = []proto.Message{&fieldmaskpb.FieldMask{}, &timestamppb.Timestamp{}, &durationpb.Duration{}}

func TestMessageSchema_wellKnownTypesAreStrings(t *testing.T) {
	// Arrange
	md := wellKnownMessage(t)

	// Act
	schema := messageSchema(md)

	// Assert: protojson encodes these as JSON strings ("a,b", RFC 3339, "3.5s").
	for _, name := range []string{"update_mask", "when", "ttl"} {
		got, ok := schema.Properties[name]
		if !ok {
			t.Fatalf("Properties missing %q", name)
		}
		if got.Type != "string" || len(got.Properties) != 0 {
			t.Errorf("%s = type %q with %d properties, want a plain string", name, got.Type, len(got.Properties))
		}
	}
}

func TestWellKnownSchemaMatchesProtojsonInput(t *testing.T) {
	// Arrange: the exact string form the schema now advertises.
	md := wellKnownMessage(t)
	in := `{"update_mask":"scaling.minReplicas,displayName","when":"2026-11-01T00:00:00Z","ttl":"3.5s"}`

	// Act
	msg := dynamicpb.NewMessage(md)
	err := protojson.Unmarshal([]byte(in), msg)

	// Assert
	if err != nil {
		t.Fatalf("protojson rejected the advertised form: %v", err)
	}
}
