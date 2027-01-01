package protomcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/lon9/minerva/pkg/mcpaccess"
	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
)

// maxResponseBytes admits the largest response a tool can return, a workspace file of 4 MiB, which
// is over gRPC's default limit with its envelope.
const maxResponseBytes = 8 << 20

// confirmRequestID is the InputRequests key protomcp's destructive-call
// path uses. Every destructive tool call has exactly one confirmation
// elicitation in flight at a time, so a constant key (rather than a
// generated one) is sufficient (see ConfirmDestructive).
const confirmRequestID = "confirm"

// Audience selects which (paas.mcp.v1.tool)-annotated RPCs RegisterAll
// exposes (ADR-0036): a Tenant-facing MCP listener must never let a Tenant
// User even see that an Operator-only tool exists (ADR-0017/ADR-0022's
// "two tiers of users, two exposure surfaces" carried over to MCP), while
// an Operator-facing listener needs both Tenant and Operator tools (an
// Operator can do everything a Tenant User can, plus Operator-only
// operations).
type Audience int

const (
	// AudienceTenant registers every RPC except operator_only=true ones.
	AudienceTenant Audience = iota
	// AudienceOperator registers every RPC regardless of operator_only.
	AudienceOperator
)

// includes reports whether a tells RegisterAll to register an RPC carrying
// opts.
func (a Audience) includes(opts *mcpv1.ToolOptions) bool {
	return a == AudienceOperator || !opts.GetOperatorOnly()
}

// ToolDescriptor is the JSON-serializable description of one resolved MCP
// tool (docs/design/docs-portal-design.md 3.3), used by
// services/mcp-adapter/cmd/mcp-docgen to render the MCP reference without
// duplicating ResolveTools' resolution logic.
type ToolDescriptor struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	Destructive  bool            `json:"destructive"`
	OperatorOnly bool            `json:"operator_only"`
}

// toolEntry pairs a resolved tool's name with the live protoreflect data
// RegisterAll needs to build a working handler (cc.Invoke target,
// dynamicpb message types) - data ToolDescriptor deliberately drops so it
// stays plain JSON.
type toolEntry struct {
	name   string
	method protoreflect.MethodDescriptor
	opts   *mcpv1.ToolOptions
}

// resolveToolEntries walks files for every RPC method carrying a
// (paas.mcp.v1.tool) option with exclude=false, whose operator_only value
// audience includes (ADR-0036). files is typically protoregistry.GlobalFiles:
// importing a generated *.pb.go package for its side effects is what makes
// that service's RPCs discoverable here, without any code in this package
// needing to reference the service by name.
//
// It returns an error, without any partial results, if two different RPCs
// resolve to the same tool name (design doc 6.3章) - almost always a
// name_override or a rename that wasn't caught during review. Both
// RegisterAll and ResolveTools build on this single walk so their resolved
// tool sets can never drift apart.
func resolveToolEntries(files *protoregistry.Files, audience Audience) ([]toolEntry, error) {
	// The hand-written tool's name is taken up front: server.AddTool would
	// silently replace one of the two.
	registered := map[string]protoreflect.FullName{waitToolName: "protomcp." + waitToolName}
	var entries []toolEntry

	var rangeErr error
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		services := fd.Services()
		for i := 0; i < services.Len(); i++ {
			methods := services.Get(i).Methods()
			for j := 0; j < methods.Len(); j++ {
				method := methods.Get(j)
				opts := toolOptionsFor(method)
				if opts == nil || opts.GetExclude() || !audience.includes(opts) {
					continue
				}

				if opts.GetDescription() == "" {
					rangeErr = fmt.Errorf(
						"protomcp: tool for %s has no description (paas.mcp.v1.tool.description is required)",
						method.FullName())
					return false
				}

				name := toolName(method, opts)
				if existing, ok := registered[name]; ok {
					rangeErr = fmt.Errorf(
						"protomcp: tool name %q registered by both %s and %s",
						name, existing, method.FullName())
					return false
				}
				registered[name] = method.FullName()

				entries = append(entries, toolEntry{name: name, method: method, opts: opts})
			}
		}
		return true
	})
	if rangeErr != nil {
		return nil, rangeErr
	}
	return entries, nil
}

// ResolveTools resolves every MCP tool audience exposes from files
// (docs/design/docs-portal-design.md 3.3), without registering anything on a live
// *mcp.Server - services/mcp-adapter/cmd/mcp-docgen uses this to render the
// MCP reference for both Tenant and Operator audiences.
func ResolveTools(files *protoregistry.Files, audience Audience) ([]ToolDescriptor, error) {
	entries, err := resolveToolEntries(files, audience)
	if err != nil {
		return nil, err
	}
	tools := make([]ToolDescriptor, 0, len(entries))
	for _, e := range entries {
		schema, err := json.Marshal(toolInputSchema(e.method.Input(), confirmFieldFor(e.opts)))
		if err != nil {
			return nil, fmt.Errorf("protomcp: marshal input schema for %s: %w", e.name, err)
		}
		tools = append(tools, ToolDescriptor{
			Name:         e.name,
			Description:  e.opts.GetDescription(),
			InputSchema:  schema,
			Destructive:  e.opts.GetDestructive(),
			OperatorOnly: e.opts.GetOperatorOnly(),
		})
	}
	if waitable := waitableEntries(entries); len(waitable) > 0 {
		schema, err := json.Marshal(waitInputSchema(waitable))
		if err != nil {
			return nil, fmt.Errorf("protomcp: marshal input schema for %s: %w", waitToolName, err)
		}
		tools = append(tools, ToolDescriptor{Name: waitToolName, Description: waitToolDescription, InputSchema: schema})
	}
	// files.RangeFiles' iteration order is unspecified, which would
	// otherwise make ResolveTools' output (and so mcp-docgen's generated
	// JSON) vary from run to run for no source reason - sort so `make docs`
	// is reproducible.
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools, nil
}

// RegisterOption narrows what RegisterAll registers.
type RegisterOption func(*registerConfig)

type registerConfig struct{ readOnly bool }

// ReadOnlyTools registers only the tools that only read, for a caller whose
// token lacks mcp:write (ADR-0034).
func ReadOnlyTools() RegisterOption {
	return func(c *registerConfig) { c.readOnly = true }
}

// RegisterAll registers every MCP tool audience exposes on server, invoking
// RPCs over cc (ADR-0035).
func RegisterAll(server *mcp.Server, cc grpc.ClientConnInterface, files *protoregistry.Files, audience Audience, options ...RegisterOption) error {
	var config registerConfig
	for _, option := range options {
		option(&config)
	}
	server.AddReceivingMiddleware(hideDestructiveToolsWithoutElicitationMiddleware())

	entries, err := resolveToolEntries(files, audience)
	if err != nil {
		return err
	}
	if config.readOnly {
		entries = slices.DeleteFunc(entries, func(e toolEntry) bool { return !mcpaccess.IsReadOnly(e.method, e.opts) })
	}
	for _, e := range entries {
		registerTool(server, cc, e.method, e.opts, e.name)
	}
	registerWaitTool(server, cc, entries)
	return nil
}

// registerTool adds a single MCP tool for method to server.
func registerTool(server *mcp.Server, cc grpc.ClientConnInterface, method protoreflect.MethodDescriptor, opts *mcpv1.ToolOptions, name string) {
	destructive := opts.GetDestructive()
	readOnly := mcpaccess.IsReadOnly(method, opts)
	tool := &mcp.Tool{
		Name:        name,
		Description: opts.GetDescription(),
		InputSchema: toolInputSchema(method.Input(), confirmFieldFor(opts)),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			IdempotentHint:  readOnly,
			DestructiveHint: &destructive,
		},
	}
	server.AddTool(tool, invokeHandler(cc, method, opts, name))
}

// invokeHandler builds the ToolHandler for method: unmarshal arguments,
// gate destructive RPCs behind ConfirmDestructive, invoke the RPC over cc,
// and marshal the response (ADR-0035 Decision 2's "RPC呼び出し"/"レスポンス"
// steps).
func invokeHandler(cc grpc.ClientConnInterface, method protoreflect.MethodDescriptor, opts *mcpv1.ToolOptions, name string) mcp.ToolHandler {
	fullMethod := fmt.Sprintf("/%s/%s", method.Parent().FullName(), method.Name())

	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		reqMsg, err := requestMessage(method, opts, name, req.Params.Arguments)
		if err != nil {
			return errorResult(err), nil
		}

		if opts.GetDestructive() {
			confirmValue := confirmFieldValue(reqMsg, opts.GetConfirmField())
			message := confirmationMessage(name, opts)

			inputRequired, err := ConfirmDestructive(req, confirmRequestID, message, confirmValue)
			if err != nil {
				return errorResult(err), nil
			}
			if inputRequired != nil {
				return inputRequired, nil
			}
		}

		if seconds := opts.GetCallTimeoutSeconds(); seconds > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
			defer cancel()
		}

		if method.IsStreamingServer() {
			return invokeStream(ctx, cc, method, fullMethod, reqMsg, name)
		}

		respMsg := dynamicpb.NewMessage(method.Output())
		if err := cc.Invoke(ctx, fullMethod, reqMsg, respMsg, grpc.MaxCallRecvMsgSize(maxResponseBytes)); err != nil {
			return rpcErrorResult(err), nil
		}

		// UseProtoNames matches schema.go's property names (proto field
		// names, e.g. "widget_id"), not protojson's camelCase default -
		// keeping the tool's declared input schema and its output
		// consistent for the caller.
		out, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(respMsg)
		if err != nil {
			return nil, fmt.Errorf("protomcp: marshal %s response: %w", name, err)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil
	}
}

// requestMessage builds the request of the tool named name from its MCP
// arguments, refusing hidden fields and missing required ones.
func requestMessage(method protoreflect.MethodDescriptor, opts *mcpv1.ToolOptions, name string, arguments []byte) (*dynamicpb.Message, error) {
	reqMsg := dynamicpb.NewMessage(method.Input())
	if len(arguments) > 0 {
		if err := protojson.Unmarshal(arguments, reqMsg); err != nil {
			hint := ""
			if strings.Contains(err.Error(), "invalid value for bytes field") {
				hint = " (bytes fields take base64: encode the value and send it again)"
			}
			return nil, fmt.Errorf("protomcp: invalid arguments for %s: %w%s", name, err, hint)
		}
	}

	if field := setHiddenField(reqMsg); field != "" {
		return nil, fmt.Errorf("protomcp: %s: %s cannot be set through MCP", name, field)
	}

	schema := toolInputSchema(method.Input(), confirmFieldFor(opts))
	if missing := missingRequired(reqMsg, schema); len(missing) > 0 {
		return nil, fmt.Errorf("protomcp: %s is missing required argument(s): %s", name, strings.Join(missing, ", "))
	}
	return reqMsg, nil
}

// confirmFieldFor returns the confirm_field of a destructive tool, else "".
func confirmFieldFor(opts *mcpv1.ToolOptions) string {
	if !opts.GetDestructive() {
		return ""
	}
	return opts.GetConfirmField()
}

// confirmationMessage words the confirmation prompt. It names the field to
// retype but never shows its value (the user must supply it themselves), and
// only claims irreversibility for tools not marked recoverable (PXV-19).
func confirmationMessage(name string, opts *mcpv1.ToolOptions) string {
	if opts.GetRecoverable() {
		return fmt.Sprintf(
			"Calling %s changes or removes a resource, but the result can be restored later. To confirm, enter the value of %q from your request.",
			name, opts.GetConfirmField())
	}
	return fmt.Sprintf(
		"Calling %s cannot be undone. To confirm, enter the value of %q from your request.",
		name, opts.GetConfirmField())
}

// listToolsMethod is the MCP "tools/list" method name. mcp.Middleware is
// installed per-method-name rather than per-request-type, and the SDK does
// not export the method-name constant it uses internally, so this package
// defines its own copy to key hideDestructiveToolsWithoutElicitationMiddleware
// off of.
const listToolsMethod = "tools/list"

// hideDestructiveToolsWithoutElicitationMiddleware implements design doc
// 6.4章's fallback for elicitation-incapable clients: a destructive tool's
// confirmation step (ConfirmDestructive) can only ever fail once its
// InputRequest reaches such a client, so this hides destructive=true tools
// from tools/list for them entirely, rather than let the calling LLM
// discover the tool and attempt (and fail) the call. Read-only and other
// non-destructive tools are unaffected.
func hideDestructiveToolsWithoutElicitationMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if method != listToolsMethod || err != nil {
				return res, err
			}
			listRes, ok := res.(*mcp.ListToolsResult)
			if !ok || sessionSupportsElicitation(req.GetSession()) {
				return res, err
			}

			nonDestructive := make([]*mcp.Tool, 0, len(listRes.Tools))
			for _, tool := range listRes.Tools {
				if tool.Annotations != nil && tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
					continue
				}
				nonDestructive = append(nonDestructive, tool)
			}
			listRes.Tools = nonDestructive
			return listRes, nil
		}
	}
}

// sessionSupportsElicitation reports whether the client on the other end of
// session declared elicitation capability: in the request's _meta from protocol
// 2026-07-28, during MCP initialize before it. It
// defaults to false (hides destructive tools) for any session type or
// initialize state it cannot positively confirm support for, since hiding a
// tool that the client could actually have handled is far less harmful than
// exposing one doomed to fail.
func sessionSupportsElicitation(session mcp.Session) bool {
	ss, ok := session.(*mcp.ServerSession)
	if !ok {
		return false
	}
	init := ss.InitializeParams()
	return init != nil && init.Capabilities != nil && init.Capabilities.Elicitation != nil
}

// confirmFieldValue reads fieldName off msg as a string for use in the
// confirmation message, or "" if the field doesn't exist (a misconfigured
// confirm_field) - this is a display detail, not a security check, so it
// degrades gracefully rather than failing the whole call.
func confirmFieldValue(msg *dynamicpb.Message, fieldName string) string {
	field := msg.Descriptor().Fields().ByName(protoreflect.Name(fieldName))
	if field == nil {
		return ""
	}
	return msg.Get(field).String()
}

// errorResult wraps err as a tool-level error result (IsError: true), which
// the calling LLM can see and react to, rather than a protocol-level
// failure (design doc 6.2章's sketch does the same for a declined
// confirmation).
func errorResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
		IsError: true,
	}
}

// rpcErrorResult reports a failed RPC as a tool-level error result of the
// form "Code: server message" (e.g. "NotFound: project not found"), so the
// model sees why the call failed. A JSON-RPC protocol error is dropped by
// some clients before it reaches the model.
func rpcErrorResult(err error) *mcp.CallToolResult {
	st, _ := status.FromError(err)
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%s: %s", st.Code(), st.Message())}},
		IsError: true,
	}
}
