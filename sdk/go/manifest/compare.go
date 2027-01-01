package manifest

import (
	"bytes"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	apiv1 "github.com/lon9/minerva/proto/paas/api/v1"
)

// Action is what apply must do to bring one resource in line with its
// declaration.
type Action string

const (
	ActionNone    Action = "none"
	ActionCreate  Action = "create"
	ActionUpdate  Action = "update"
	ActionReplace Action = "replace"
)

// Change is the outcome of comparing a declaration with the live resource.
type Change struct {
	Action Action
	// Paths are the leaf field paths (snake_case, dotted) to send as the
	// update mask. For ActionReplace they are the mutable differences that
	// would be lost with the old resource.
	Paths []string
	// Immutable are the paths whose declared value differs from an
	// immutable field of the live resource; only a replacement can apply them.
	Immutable []string
}

// Compare diffs the declared spec (a Create request) against the live
// resource, nil when it does not exist yet.
//
// Only fields the manifest declares are compared. A field is matched to the
// resource's field of the same name; one the resource lacks (identity and
// scope fields) is skipped. Without a record of what the manifest wrote, a zero
// scalar counts as not declared, because proto3 scalars carry no presence
// (CompareDeclared lifts this). Repeated and map fields are compared whole.
func Compare(desired, actual proto.Message) (Change, error) {
	return CompareDeclared(desired, actual, nil)
}

// CompareDeclared is Compare for a manifest resource: declared (Resource.Declared)
// names the field paths the manifest wrote, so a zero value written on purpose
// ("highAvailability: false") counts as declared and is reset on the resource.
func CompareDeclared(desired, actual proto.Message, declared map[string]bool) (Change, error) {
	if actual == nil {
		return Change{Action: ActionCreate}, nil
	}
	var c Change
	diffMessage(desired.ProtoReflect(), actual.ProtoReflect(), "", declared, &c)
	switch {
	case len(c.Immutable) > 0:
		c.Action = ActionReplace
	case len(c.Paths) > 0:
		c.Action = ActionUpdate
	default:
		c.Action = ActionNone
	}
	return c, nil
}

func diffMessage(want, have protoreflect.Message, prefix string, declared map[string]bool, c *Change) {
	fields := want.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		wf := fields.Get(i)
		path := prefix + string(wf.Name())
		if !want.Has(wf) && !declared[path] {
			continue
		}
		hf := have.Descriptor().Fields().ByName(wf.Name())
		if hf == nil || hf.Kind() != wf.Kind() || hf.Cardinality() != wf.Cardinality() {
			continue
		}
		if isPlainMessage(wf) {
			diffMessage(want.Get(wf).Message(), have.Get(hf).Message(), path+".", declared, c)
			continue
		}
		if valuesEqual(wf, want.Get(wf), have.Get(hf)) {
			continue
		}
		if isImmutable(hf) {
			c.Immutable = append(c.Immutable, path)
		} else {
			c.Paths = append(c.Paths, path)
		}
	}
}

func isPlainMessage(fd protoreflect.FieldDescriptor) bool {
	return fd.Message() != nil && !fd.IsList() && !fd.IsMap()
}

func isImmutable(fd protoreflect.FieldDescriptor) bool {
	v, _ := proto.GetExtension(fd.Options(), apiv1.E_Immutable).(bool)
	return v
}

func valuesEqual(fd protoreflect.FieldDescriptor, a, b protoreflect.Value) bool {
	switch {
	case fd.IsList():
		la, lb := a.List(), b.List()
		if la.Len() != lb.Len() {
			return false
		}
		for i := 0; i < la.Len(); i++ {
			if !singularEqual(fd, la.Get(i), lb.Get(i)) {
				return false
			}
		}
		return true
	case fd.IsMap():
		ma, mb := a.Map(), b.Map()
		if ma.Len() != mb.Len() {
			return false
		}
		equal := true
		ma.Range(func(k protoreflect.MapKey, va protoreflect.Value) bool {
			equal = mb.Has(k) && singularEqual(fd.MapValue(), va, mb.Get(k))
			return equal
		})
		return equal
	default:
		return singularEqual(fd, a, b)
	}
}

func singularEqual(fd protoreflect.FieldDescriptor, a, b protoreflect.Value) bool {
	switch fd.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return proto.Equal(a.Message().Interface(), b.Message().Interface())
	case protoreflect.BytesKind:
		return bytes.Equal(a.Bytes(), b.Bytes())
	default:
		return a.Interface() == b.Interface()
	}
}
