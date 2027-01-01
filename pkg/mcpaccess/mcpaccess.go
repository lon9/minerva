// Package mcpaccess decides what a token issued to an MCP client may call
// (ADR-0034). Such a token has the audience Audience and reaches only the RPCs
// that are MCP tools: those that read with ScopeRead, all of them with
// ScopeWrite. It is the one rule shared by the services that enforce it
// (ForwardAuth and the internal listeners) and by the MCP Adapter, which offers
// only the tools the token can call.
package mcpaccess

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
)

const (
	// Audience is the `aud` of an MCP client's access token.
	Audience = "minerva-mcp"
	// ScopeRead lets an MCP client call the tools that only read.
	ScopeRead = "mcp:read"
	// ScopeWrite lets an MCP client call every tool.
	ScopeWrite = "mcp:write"
)

// readPrefixes are the RPC-name prefixes of methods that only read state.
var readPrefixes = []string{"Get", "List", "Query", "Peek"}

// IsReadOnly reports whether the tool method only reads: its name says so, it is
// not destructive, and its response carries nothing that would let the caller
// write (requires_write).
func IsReadOnly(method protoreflect.MethodDescriptor, opts *mcpv1.ToolOptions) bool {
	if opts.GetDestructive() || opts.GetRequiresWrite() {
		return false
	}
	name := string(method.Name())
	return slices.ContainsFunc(readPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

// Allows reports whether an MCP token with scopes may call procedure
// ("/package.Service/Method"). Anything that is not an MCP tool is refused,
// whatever the scopes.
func Allows(procedure string, scopes []string) bool {
	readOnly, isTool := toolProcedures[procedure]
	if !isTool {
		return false
	}
	if slices.Contains(scopes, ScopeWrite) {
		return true
	}
	return readOnly && slices.Contains(scopes, ScopeRead)
}
