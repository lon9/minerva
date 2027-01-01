// Package fieldmask is the shared handling of `update_mask` for Update RPCs (ADR-0130
// decision 7): validating the mask against the resource message, refusing changes to
// fields marked (paas.api.v1.immutable), and applying only the masked fields.
//
// The resource is the proto message carried in the request; the mask names which of its
// fields the caller means to change. Paths use proto field names (snake_case) and may
// descend through singular message fields ("scaling.min_replicas"). A lone "*" means
// every top-level field.
package fieldmask

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	apiv1 "github.com/lon9/minerva/proto/paas/api/v1"
)

var (
	// ErrInvalidMask marks a mask that is empty or names a path the resource does not have.
	// Services map it to connect.CodeInvalidArgument.
	ErrInvalidMask = errors.New("invalid update_mask")
	// ErrImmutable marks a mask that would change an immutable field. Services map it to
	// connect.CodeFailedPrecondition.
	ErrImmutable = errors.New("immutable field cannot be changed")
)

const wildcard = "*"

// Resolve validates mask against msg's type and returns its paths sorted and deduplicated.
// A nil or empty mask is refused: an update that names nothing would do nothing.
func Resolve(msg proto.Message, mask *fieldmaskpb.FieldMask) ([]string, error) {
	md := msg.ProtoReflect().Descriptor()
	paths := mask.GetPaths()
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w: must name at least one field", ErrInvalidMask)
	}
	if slices.Contains(paths, wildcard) {
		if len(paths) != 1 {
			return nil, fmt.Errorf("%w: %q cannot be combined with other paths", ErrInvalidMask, wildcard)
		}
		fields := md.Fields()
		out := make([]string, 0, fields.Len())
		for i := 0; i < fields.Len(); i++ {
			out = append(out, string(fields.Get(i).Name()))
		}
		slices.Sort(out)
		return out, nil
	}
	out := slices.Clone(paths)
	slices.Sort(out)
	out = slices.Compact(out)
	for _, p := range out {
		if _, err := walk(md, p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// walk resolves a path to the field descriptors along it.
func walk(md protoreflect.MessageDescriptor, path string) ([]protoreflect.FieldDescriptor, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: empty path", ErrInvalidMask)
	}
	parts := strings.Split(path, ".")
	chain := make([]protoreflect.FieldDescriptor, 0, len(parts))
	for i, part := range parts {
		fd := md.Fields().ByName(protoreflect.Name(part))
		if fd == nil {
			return nil, fmt.Errorf("%w: unknown path %q", ErrInvalidMask, path)
		}
		chain = append(chain, fd)
		if i == len(parts)-1 {
			break
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			return nil, fmt.Errorf("%w: path %q descends into %q, which is not a singular message", ErrInvalidMask, path, part)
		}
		md = fd.Message()
	}
	return chain, nil
}

func isImmutable(fd protoreflect.FieldDescriptor) bool {
	v, _ := proto.GetExtension(fd.Options(), apiv1.E_Immutable).(bool)
	return v
}

// CheckImmutable returns ErrImmutable when a masked path would change an immutable field:
// the field itself, or one inside a masked message. A field set to its current value is
// not a change. paths must come from Resolve.
func CheckImmutable(current, desired proto.Message, paths []string) error {
	for _, p := range paths {
		chain, err := walk(current.ProtoReflect().Descriptor(), p)
		if err != nil {
			return err
		}
		if err := checkValue(current.ProtoReflect(), desired.ProtoReflect(), chain, p); err != nil {
			return err
		}
	}
	return nil
}

// checkValue compares one chain of fields. An immutable field anywhere on the chain
// whose value differs is a violation; at the leaf the whole subtree is inspected.
func checkValue(cur, des protoreflect.Message, chain []protoreflect.FieldDescriptor, path string) error {
	fd := chain[0]
	if len(chain) > 1 {
		if isImmutable(fd) && !valueEqual(fd, cur, des) {
			return immutableErr(path)
		}
		return checkValue(cur.Get(fd).Message(), des.Get(fd).Message(), chain[1:], path)
	}
	return checkSubtree(cur, des, fd, path)
}

func checkSubtree(cur, des protoreflect.Message, fd protoreflect.FieldDescriptor, path string) error {
	if isImmutable(fd) && !valueEqual(fd, cur, des) {
		return immutableErr(path)
	}
	if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
		return nil
	}
	curSub, desSub := cur.Get(fd).Message(), des.Get(fd).Message()
	fields := fd.Message().Fields()
	for i := 0; i < fields.Len(); i++ {
		sub := fields.Get(i)
		if err := checkSubtree(curSub, desSub, sub, path+"."+string(sub.Name())); err != nil {
			return err
		}
	}
	return nil
}

func valueEqual(fd protoreflect.FieldDescriptor, a, b protoreflect.Message) bool {
	return a.Get(fd).Equal(b.Get(fd))
}

func immutableErr(path string) error {
	return fmt.Errorf("%w: %s", ErrImmutable, path)
}

// Apply copies the masked fields from src into dst and leaves every other field of dst
// alone. A masked field that is unset in src is cleared in dst. Values are copied, so dst
// never aliases src. paths must come from Resolve.
func Apply(dst, src proto.Message, paths []string) error {
	d, s := dst.ProtoReflect(), src.ProtoReflect()
	if d.Descriptor().FullName() != s.Descriptor().FullName() {
		return fmt.Errorf("%w: cannot apply %s onto %s", ErrInvalidMask, s.Descriptor().FullName(), d.Descriptor().FullName())
	}
	for _, p := range paths {
		chain, err := walk(d.Descriptor(), p)
		if err != nil {
			return err
		}
		applyChain(d, s, chain)
	}
	return nil
}

func applyChain(dst, src protoreflect.Message, chain []protoreflect.FieldDescriptor) {
	fd := chain[0]
	if len(chain) > 1 {
		if !src.Has(fd) {
			// Nothing to copy from, so every field below is unset: clear just that leaf.
			if dst.Has(fd) {
				clearChain(dst.Mutable(fd).Message(), chain[1:])
			}
			return
		}
		applyChain(dst.Mutable(fd).Message(), src.Get(fd).Message(), chain[1:])
		return
	}
	if !src.Has(fd) {
		dst.Clear(fd)
		return
	}
	dst.Set(fd, cloneValue(dst, fd, src.Get(fd)))
}

func clearChain(m protoreflect.Message, chain []protoreflect.FieldDescriptor) {
	if len(chain) == 1 {
		m.Clear(chain[0])
		return
	}
	if m.Has(chain[0]) {
		clearChain(m.Mutable(chain[0]).Message(), chain[1:])
	}
}

// cloneValue deep-copies v into a value owned by dst.
func cloneValue(dst protoreflect.Message, fd protoreflect.FieldDescriptor, v protoreflect.Value) protoreflect.Value {
	switch {
	case fd.IsList():
		out := dst.NewField(fd)
		list, src := out.List(), v.List()
		for i := 0; i < src.Len(); i++ {
			list.Append(cloneElem(fd, src.Get(i)))
		}
		return out
	case fd.IsMap():
		out := dst.NewField(fd)
		m, src := out.Map(), v.Map()
		src.Range(func(k protoreflect.MapKey, mv protoreflect.Value) bool {
			m.Set(k, cloneElem(fd.MapValue(), mv))
			return true
		})
		return out
	}
	return cloneElem(fd, v)
}

func cloneElem(fd protoreflect.FieldDescriptor, v protoreflect.Value) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return protoreflect.ValueOfMessage(proto.Clone(v.Message().Interface()).ProtoReflect())
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes(slices.Clone(v.Bytes()))
	}
	return v
}
