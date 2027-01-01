package protonaming_test

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/lon9/minerva/proto/paas/kv/v1"
	_ "github.com/lon9/minerva/proto/paas/manifest/v1"
	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
	_ "github.com/lon9/minerva/proto/paas/secret/v1"
	_ "github.com/lon9/minerva/proto/paas/workspace/v1"
)

// The rules of ADR-0184 for messages. Each test lists every offender at once.

// A point of a series carries only `time`: there is nothing to qualify it with.
func TestTimestampFieldsEndInTime(t *testing.T) {
	var bad []string
	eachField(t, func(f protoreflect.FieldDescriptor) {
		if f.Message() == nil || f.Message().FullName() != "google.protobuf.Timestamp" {
			return
		}
		if name := string(f.Name()); name != "time" && !strings.HasSuffix(name, "_time") && (!f.IsList() || !strings.HasSuffix(name, "_times")) {
			bad = append(bad, string(f.FullName()))
		}
	})
	reportAll(t, "a Timestamp field ends in _time", bad)
}

func TestDeleteRPCsReturnTheirOwnResponse(t *testing.T) {
	var bad []string
	eachMethod(t, func(m protoreflect.MethodDescriptor) {
		if !strings.HasPrefix(string(m.Name()), "Delete") {
			return
		}
		if m.Output().Name() != m.Name()+"Response" {
			bad = append(bad, string(m.FullName())+" returns "+string(m.Output().Name()))
		}
	})
	reportAll(t, "Delete<Resource> returns Delete<Resource>Response", bad)
}

func eachField(t *testing.T, visit func(protoreflect.FieldDescriptor)) {
	t.Helper()
	eachMessage(t, func(m protoreflect.MessageDescriptor) {
		for i := 0; i < m.Fields().Len(); i++ {
			visit(m.Fields().Get(i))
		}
	})
}

func reportAll(t *testing.T, rule string, bad []string) {
	t.Helper()
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("%s; these do not:\n  %s", rule, strings.Join(bad, "\n  "))
	}
}

func eachMethod(t *testing.T, visit func(protoreflect.MethodDescriptor)) {
	t.Helper()
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package()), "paas.") {
			return true
		}
		for i := 0; i < fd.Services().Len(); i++ {
			methods := fd.Services().Get(i).Methods()
			for j := 0; j < methods.Len(); j++ {
				visit(methods.Get(j))
			}
		}
		return true
	})
}

// identifiedOtherwise are resources whose request names them by something other
// than their own name, and why.
var identifiedOtherwise = map[string]string{
	"McpClient":       "client_id is OAuth's own word for it",
	"RetentionPolicy": "a Project has exactly one",
	"ConnectionInfo":  "a Database or KVStore has exactly one",
}

func TestRequestsIdentifyTheirResourceByItsFullName(t *testing.T) {
	var bad []string
	eachMethod(t, func(m protoreflect.MethodDescriptor) {
		resource, ok := identifiedResource(m)
		if !ok || identifiedOtherwise[resource] != "" {
			return
		}
		fields := m.Input().Fields()
		want := snakeCase(resource)
		if fields.Len() == 0 || fields.ByName(protoreflect.Name(want+"_id")) != nil || fields.ByName(protoreflect.Name(want+"_name")) != nil {
			return
		}
		bad = append(bad, string(m.FullName())+" has no "+want+"_id or "+want+"_name")
	})
	reportAll(t, "Get and Delete identify the resource by <resource>_id or <resource>_name", bad)
}

// namesSomethingNew are the verbs whose name field is given to a resource, not
// used to find one, or filters a list.
var namesSomethingNew = []string{"Create", "Update", "List", "Register", "Deploy", "GetCurrentUser"}

func TestRequestsHaveNoBareIdentifier(t *testing.T) {
	var bad []string
	eachMethod(t, func(m protoreflect.MethodDescriptor) {
		if slices.ContainsFunc(namesSomethingNew, func(verb string) bool { return strings.HasPrefix(string(m.Name()), verb) }) {
			return
		}
		for _, field := range []protoreflect.Name{"id", "name"} {
			if m.Input().Fields().ByName(field) != nil {
				bad = append(bad, string(m.FullName())+" takes a bare "+string(field))
			}
		}
	})
	reportAll(t, "a request names the resource it acts on by <resource>_id or <resource>_name", bad)
}

func TestConfirmFieldNamesAFieldOfTheRequest(t *testing.T) {
	var bad []string
	eachMethod(t, func(m protoreflect.MethodDescriptor) {
		tool, _ := proto.GetExtension(m.Options(), mcpv1.E_Tool).(*mcpv1.ToolOptions)
		if name := tool.GetConfirmField(); name != "" && m.Input().Fields().ByName(protoreflect.Name(name)) == nil {
			bad = append(bad, string(m.FullName())+" confirms "+name)
		}
	})
	reportAll(t, "confirm_field names a field of the request", bad)
}

// identifiedResource returns the resource a Get or Delete acts on. A Get that
// returns something else (GetUsage, GetConnectionInfo) reads about a resource
// rather than returning it.
func identifiedResource(m protoreflect.MethodDescriptor) (string, bool) {
	name := string(m.Name())
	resource, isDelete := strings.CutPrefix(name, "Delete")
	if !isDelete {
		var isGet bool
		if resource, isGet = strings.CutPrefix(name, "Get"); !isGet {
			return "", false
		}
	}
	// Custom, Common, Operator and Platform say which of the resources, not what they are.
	for _, qualifier := range []string{"Custom", "Common", "Operator", "Platform"} {
		if resource != "CustomDomain" {
			resource = strings.TrimPrefix(resource, qualifier)
		}
	}
	return resource, isDelete || string(m.Output().Name()) == resource
}

func snakeCase(name string) string {
	name = strings.ReplaceAll(name, "GitHub", "Github")
	var b strings.Builder
	runes := []rune(name)
	for i, r := range runes {
		upper := r >= 'A' && r <= 'Z'
		if upper && i > 0 && (runes[i-1] < 'A' || runes[i-1] > 'Z' || (i+1 < len(runes) && runes[i+1] > 'Z')) {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}
