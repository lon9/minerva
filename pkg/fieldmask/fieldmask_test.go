package fieldmask_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	apiv1 "github.com/lon9/minerva/proto/paas/api/v1"

	"github.com/lon9/minerva/pkg/fieldmask"
)

// newResource builds, without generated code, a message shaped like an API resource:
//
//	name (immutable), display_name, tags (repeated), scaling{min_replicas, kind (immutable)}
func newResource(t *testing.T) protoreflect.MessageDescriptor {
	t.Helper()
	immutable := func() *descriptorpb.FieldOptions {
		opts := &descriptorpb.FieldOptions{}
		proto.SetExtension(opts, apiv1.E_Immutable, true)
		return opts
	}
	field := func(name string, num int32, typ descriptorpb.FieldDescriptorProto_Type) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name: new(name), JsonName: new(name), Number: new(num),
			Type: typ.Enum(), Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		}
	}
	name := field("name", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING)
	name.Options = immutable()
	tags := field("tags", 3, descriptorpb.FieldDescriptorProto_TYPE_STRING)
	tags.Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
	scaling := field("scaling", 4, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE)
	scaling.TypeName = new(".fmtest.Scaling")
	kind := field("kind", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING)
	kind.Options = immutable()

	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: new("fmtest.proto"), Package: new("fmtest"), Syntax: new("proto3"),
		Dependency: []string{"paas/api/v1/options.proto"},
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: new("Scaling"), Field: []*descriptorpb.FieldDescriptorProto{
				field("min_replicas", 1, descriptorpb.FieldDescriptorProto_TYPE_INT32), kind}},
			{Name: new("Resource"), Field: []*descriptorpb.FieldDescriptorProto{
				name, field("display_name", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING), tags, scaling}},
		},
	}, protoregistry.GlobalFiles)
	require.NoError(t, err)
	return fd.Messages().ByName("Resource")
}

func resource(t *testing.T, md protoreflect.MessageDescriptor, name, display string, minReplicas int32, kind string) *dynamicpb.Message {
	t.Helper()
	m := dynamicpb.NewMessage(md)
	set := func(msg *dynamicpb.Message, f string, v protoreflect.Value) {
		msg.Set(msg.Descriptor().Fields().ByName(protoreflect.Name(f)), v)
	}
	set(m, "name", protoreflect.ValueOfString(name))
	set(m, "display_name", protoreflect.ValueOfString(display))
	sc := dynamicpb.NewMessage(md.Fields().ByName("scaling").Message())
	set(sc, "min_replicas", protoreflect.ValueOfInt32(minReplicas))
	set(sc, "kind", protoreflect.ValueOfString(kind))
	set(m, "scaling", protoreflect.ValueOfMessage(sc))
	return m
}

func mask(paths ...string) *fieldmaskpb.FieldMask { return &fieldmaskpb.FieldMask{Paths: paths} }

func TestResolve_RejectsInvalidMasks(t *testing.T) {
	md := newResource(t)
	tests := map[string]*fieldmaskpb.FieldMask{
		"nil mask":              nil,
		"empty mask":            mask(),
		"unknown field":         mask("nope"),
		"unknown nested field":  mask("scaling.nope"),
		"descend into scalar":   mask("display_name.x"),
		"descend into repeated": mask("tags.x"),
		"empty path":            mask(""),
		"wildcard mixed":        mask("*", "display_name"),
	}
	for label, m := range tests {
		t.Run(label, func(t *testing.T) {
			// Act
			_, err := fieldmask.Resolve(dynamicpb.NewMessage(md), m)

			// Assert
			require.ErrorIs(t, err, fieldmask.ErrInvalidMask)
		})
	}
}

func TestResolve_NormalizesPaths(t *testing.T) {
	md := newResource(t)

	t.Run("dedupes and sorts", func(t *testing.T) {
		paths, err := fieldmask.Resolve(dynamicpb.NewMessage(md), mask("tags", "display_name", "tags"))
		require.NoError(t, err)
		require.Equal(t, []string{"display_name", "tags"}, paths)
	})
	t.Run("star expands to every top-level field", func(t *testing.T) {
		paths, err := fieldmask.Resolve(dynamicpb.NewMessage(md), mask("*"))
		require.NoError(t, err)
		require.Equal(t, []string{"display_name", "name", "scaling", "tags"}, paths)
	})
	t.Run("nested path is accepted", func(t *testing.T) {
		paths, err := fieldmask.Resolve(dynamicpb.NewMessage(md), mask("scaling.min_replicas"))
		require.NoError(t, err)
		require.Equal(t, []string{"scaling.min_replicas"}, paths)
	})
}

func TestCheckImmutable(t *testing.T) {
	md := newResource(t)
	current := resource(t, md, "web", "Web", 1, "a")

	t.Run("changed immutable field is rejected", func(t *testing.T) {
		desired := resource(t, md, "other", "Web", 1, "a")
		err := fieldmask.CheckImmutable(current, desired, []string{"name"})
		require.ErrorIs(t, err, fieldmask.ErrImmutable)
		require.Contains(t, err.Error(), "name")
	})
	t.Run("unchanged immutable field is ignored", func(t *testing.T) {
		desired := resource(t, md, "web", "New", 1, "a")
		require.NoError(t, fieldmask.CheckImmutable(current, desired, []string{"name", "display_name"}))
	})
	t.Run("changed mutable field is allowed", func(t *testing.T) {
		desired := resource(t, md, "web", "New", 1, "a")
		require.NoError(t, fieldmask.CheckImmutable(current, desired, []string{"display_name"}))
	})
	t.Run("nested immutable field is rejected", func(t *testing.T) {
		desired := resource(t, md, "web", "Web", 1, "b")
		err := fieldmask.CheckImmutable(current, desired, []string{"scaling.kind"})
		require.ErrorIs(t, err, fieldmask.ErrImmutable)
	})
	t.Run("whole nested message containing a changed immutable field is rejected", func(t *testing.T) {
		desired := resource(t, md, "web", "Web", 1, "b")
		err := fieldmask.CheckImmutable(current, desired, []string{"scaling"})
		require.ErrorIs(t, err, fieldmask.ErrImmutable)
	})
	t.Run("whole nested message with same immutable field is allowed", func(t *testing.T) {
		desired := resource(t, md, "web", "Web", 5, "a")
		require.NoError(t, fieldmask.CheckImmutable(current, desired, []string{"scaling"}))
	})
}

func TestApply_CopiesOnlyMaskedFields(t *testing.T) {
	md := newResource(t)

	t.Run("top-level field", func(t *testing.T) {
		dst := resource(t, md, "web", "Old", 1, "a")
		src := resource(t, md, "ignored", "New", 9, "z")
		require.NoError(t, fieldmask.Apply(dst, src, []string{"display_name"}))
		require.True(t, proto.Equal(resource(t, md, "web", "New", 1, "a"), dst))
	})
	t.Run("nested field leaves siblings alone", func(t *testing.T) {
		dst := resource(t, md, "web", "Old", 1, "a")
		src := resource(t, md, "web", "Old", 7, "z")
		require.NoError(t, fieldmask.Apply(dst, src, []string{"scaling.min_replicas"}))
		require.True(t, proto.Equal(resource(t, md, "web", "Old", 7, "a"), dst))
	})
	t.Run("unset source field clears destination", func(t *testing.T) {
		dst := resource(t, md, "web", "Old", 1, "a")
		src := dynamicpb.NewMessage(md)
		require.NoError(t, fieldmask.Apply(dst, src, []string{"display_name", "scaling.min_replicas"}))
		require.Equal(t, "", dst.Get(md.Fields().ByName("display_name")).String())
		sc := dst.Get(md.Fields().ByName("scaling")).Message()
		require.EqualValues(t, 0, sc.Get(sc.Descriptor().Fields().ByName("min_replicas")).Int())
		require.Equal(t, "a", sc.Get(sc.Descriptor().Fields().ByName("kind")).String())
	})
	t.Run("repeated field is replaced, not appended, and does not alias the source", func(t *testing.T) {
		dst := resource(t, md, "web", "Old", 1, "a")
		tags := md.Fields().ByName("tags")
		dst.Mutable(tags).List().Append(protoreflect.ValueOfString("old"))
		src := resource(t, md, "web", "Old", 1, "a")
		src.Mutable(tags).List().Append(protoreflect.ValueOfString("x"))
		src.Mutable(tags).List().Append(protoreflect.ValueOfString("y"))
		require.NoError(t, fieldmask.Apply(dst, src, []string{"tags"}))
		src.Mutable(tags).List().Set(0, protoreflect.ValueOfString("mutated"))
		require.Equal(t, 2, dst.Get(tags).List().Len())
		require.Equal(t, "x", dst.Get(tags).List().Get(0).String())
	})
	t.Run("mismatched message types are rejected", func(t *testing.T) {
		dst := resource(t, md, "web", "Old", 1, "a")
		other := dynamicpb.NewMessage(md.Fields().ByName("scaling").Message())
		require.ErrorIs(t, fieldmask.Apply(dst, other, []string{"display_name"}), fieldmask.ErrInvalidMask)
	})
}
