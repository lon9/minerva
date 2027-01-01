// Package mcpadapter wires an mcp.Server up with every MCP tool the
// Control Plane exposes. cmd/mcp-adapter calls RegisterAll at startup on the
// servers its requests share, and forwards each request's token to the RPCs
// (ADR-0034 Decision 2).
package mcpadapter

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoregistry"

	// Links every generated proto package into protoregistry.GlobalFiles, so
	// the adapter binary and this package's tests see the same tools.
	_ "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// RegisterAll registers every proto-annotated RPC audience includes as an
// MCP tool (protomcp.RegisterAll, walking protoregistry.GlobalFiles -
// ADR-0035) on server, invoking RPCs over cc. cmd/mcp-adapter calls this
// once per listener - AudienceTenant for its public listener, AudienceOperator
// for its internal-only one (ADR-0036). Importing a generated service
// package anywhere in cmd/mcp-adapter's binary is what makes its RPCs
// MCP-discoverable here (ADR-0035 7章); Phase 0 has no proto RPCs
// annotated yet (mcp-adapter-implementation-todo.md Phase 1/2 add the
// option to IAM/Project service-by-service).
//
// The one tool not generated from an RPC, wait_for_resource, lives in protomcp
// (design doc 6.5): the set it can wait on comes from the same proto walk, and
// its name is reserved there against collisions.
func RegisterAll(server *mcp.Server, cc grpc.ClientConnInterface, audience protomcp.Audience, options ...protomcp.RegisterOption) error {
	return protomcp.RegisterAll(server, cc, protoregistry.GlobalFiles, audience, options...)
}
