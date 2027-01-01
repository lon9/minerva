package manifest

import (
	"google.golang.org/protobuf/reflect/protoreflect"
)

// declaredPaths lists the field paths (snake_case, dotted) that a spec mapping
// sets, zero values included. proto3 scalars carry no presence, so the parsed
// message cannot tell "false" from "not written"; this record can, which lets
// Compare reset a field to its zero value when the manifest says so.
// A message-typed field is descended into when written as a mapping; lists,
// maps and well-known types (written as scalars) are recorded whole.
func declaredPaths(m map[string]any, md protoreflect.MessageDescriptor) map[string]bool {
	out := map[string]bool{}
	collectDeclared(m, md, "", out)
	return out
}

func collectDeclared(m map[string]any, md protoreflect.MessageDescriptor, prefix string, out map[string]bool) {
	fields := md.Fields()
	byKey := make(map[string]protoreflect.FieldDescriptor, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		byKey[normalizeField(string(fd.Name()))] = fd
	}
	for key, v := range m {
		fd, ok := byKey[normalizeField(key)]
		if !ok || v == nil {
			continue // unknown keys are rejected by protojson; null is "unset"
		}
		path := prefix + string(fd.Name())
		if sub, isMap := v.(map[string]any); isMap && isPlainMessage(fd) {
			out[path] = true
			collectDeclared(sub, fd.Message(), path+".", out)
			continue
		}
		out[path] = true
	}
}
