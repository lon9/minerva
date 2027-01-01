// Package protomcp registers MCP tools for RPCs annotated with the
// (paas.mcp.v1.tool) MethodOptions extension by walking proto reflection
// data at runtime (ADR-0035): new services and RPCs become MCP tools
// without any new Go code in this package, as long as the proto option is
// set.
package protomcp

import (
	"strings"
	"unicode"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
)

// toolOptionsFor returns the (paas.mcp.v1.tool) MethodOptions attached to
// method, or nil if the RPC carries none. Per ADR-0035 Decision 1, this is
// an opt-in scheme: no option at all means the RPC must not be published as
// an MCP tool, same as if exclude=true had been set explicitly.
func toolOptionsFor(method protoreflect.MethodDescriptor) *mcpv1.ToolOptions {
	opts := method.Options()
	if opts == nil || !proto.HasExtension(opts, mcpv1.E_Tool) {
		return nil
	}
	return proto.GetExtension(opts, mcpv1.E_Tool).(*mcpv1.ToolOptions)
}

// fieldOptionsFor returns the (paas.mcp.v1.field) FieldOptions attached to f,
// or nil if f carries none. Unlike toolOptionsFor this is not opt-in gating
// behavior - a field with no option simply gets no JSON Schema description
// (mcp-adapter-implementation-todo.md Phase 2.6続き).
func fieldOptionsFor(f protoreflect.FieldDescriptor) *mcpv1.FieldOptions {
	opts := f.Options()
	if opts == nil || !proto.HasExtension(opts, mcpv1.E_Field) {
		return nil
	}
	return proto.GetExtension(opts, mcpv1.E_Field).(*mcpv1.FieldOptions)
}

// toolName derives the MCP tool name for method (ADR-0035 Decision 2):
// opts.NameOverride if set, otherwise the mechanical concatenation
// "<service short name>_<method snake_case>". Deriving the name from the
// full service name (not a heuristically-shortened one) is what makes this
// always unique per RPC, closing the iam_whoami-style naming collision
// ADR-0035's Context section found in the earlier hand-written design.
func toolName(method protoreflect.MethodDescriptor, opts *mcpv1.ToolOptions) string {
	if opts.GetNameOverride() != "" {
		return opts.GetNameOverride()
	}
	service := string(method.Parent().Name())
	return serviceShortName(service) + "_" + toSnakeCase(string(method.Name()))
}

// serviceShortName strips a trailing "Service" suffix and snake_cases the
// rest. No further heuristics (e.g. splitting verb/resource) are applied -
// ADR-0035 Decision 2 deliberately keeps this mechanical; RPCs that want a
// friendlier name use name_override instead.
func serviceShortName(serviceName string) string {
	return toSnakeCase(strings.TrimSuffix(serviceName, "Service"))
}

// toSnakeCase inserts '_' before every uppercase letter that isn't the
// first character, then lowercases the whole string. This is a purely
// mechanical uppercase-boundary splitter (ADR-0035 Decision 2 explicitly
// rejects clever verb/resource-aware splitting as a fragile heuristic).
func toSnakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
