package protomcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp/testdata/testpb"
)

// fakeConn is a minimal grpc.ClientConnInterface recording the last Invoke
// call, so tests can assert what protomcp actually sent over the wire
// without a real gRPC server.
type fakeConn struct {
	invokedMethod string
	invokedArgs   proto.Message
	reply         proto.Message
	err           error
}

func (f *fakeConn) Invoke(_ context.Context, method string, args, reply any, _ ...grpc.CallOption) error {
	f.invokedMethod = method
	if m, ok := args.(proto.Message); ok {
		f.invokedArgs = proto.Clone(m)
	}
	if f.err != nil {
		return f.err
	}
	if f.reply != nil {
		proto.Merge(reply.(proto.Message), f.reply)
	}
	return nil
}

func (f *fakeConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("fakeConn: streaming RPCs are not used by protomcp")
}

// connectTestServer registers WidgetService (from the shared testdata
// fixture) against cc and connects an in-memory client whose
// ElicitationHandler is elicit, returning the live client session tests
// call ListTools/CallTool against.
func connectTestServer(t *testing.T, cc *fakeConn, elicit func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)) *mcp.ClientSession {
	t.Helper()
	return connectTestServerWithAudience(t, cc, elicit, AudienceTenant)
}

func connectTestServerWithAudience(t *testing.T, cc *fakeConn, elicit func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error), audience Audience) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()

	server := mcp.NewServer(&mcp.Implementation{Name: "test-mcp-adapter", Version: "0.0.1"}, nil)
	if err := RegisterAll(server, cc, protoregistry.GlobalFiles, audience); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server Connect: %v", err)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: elicit,
	})
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func listToolNames(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	result, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		byName[tool.Name] = tool
	}
	return byName
}

func TestRegisterAll_registersOnlyOptedInNonExcludedRPCsWithCorrectAnnotations(t *testing.T) {
	// Arrange & Act: an elicit handler is set (even though this test never
	// exercises it) so the client declares elicitation capability - the
	// filtering exercised by TestRegisterAll_hidesDestructiveToolsFromClientsWithoutElicitationCapability
	// would otherwise hide widget_delete_widget from this listing too.
	unusedElicit := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, errors.New("not expected to be called")
	}
	cs := connectTestServer(t, &fakeConn{}, unusedElicit)
	tools := listToolNames(t, cs)

	// Assert: ADR-0035 Decision 1/2 - opt-in only, exclude=true skipped,
	// name_override honored, destructive maps to ReadOnlyHint=false.
	for _, name := range []string{"widget_internal_widget_op", "widget_unannotated_op"} {
		if _, ok := tools[name]; ok {
			t.Errorf("tool %q must not be registered (exclude=true or no option)", name)
		}
	}

	get, ok := tools["widget_get_widget"]
	if !ok {
		t.Fatal("tool \"widget_get_widget\" not registered")
	}
	if get.Annotations == nil || !get.Annotations.ReadOnlyHint {
		t.Errorf("widget_get_widget.Annotations.ReadOnlyHint = %+v, want true", get.Annotations)
	}

	create, ok := tools["widget_create"]
	if !ok {
		t.Fatal("name_override tool \"widget_create\" not registered")
	}
	// IMP-33: a non-destructive write (CreateWidget) is not read-only.
	if create.Annotations == nil || create.Annotations.ReadOnlyHint {
		t.Errorf("widget_create.Annotations.ReadOnlyHint = %+v, want false (non-destructive write)", create.Annotations)
	}

	del, ok := tools["widget_delete_widget"]
	if !ok {
		t.Fatal("tool \"widget_delete_widget\" not registered")
	}
	if del.Annotations == nil || del.Annotations.ReadOnlyHint {
		t.Errorf("widget_delete_widget.Annotations.ReadOnlyHint = %+v, want false", del.Annotations)
	}
}

func TestRegisterAll_hidesDestructiveToolsFromClientsWithoutElicitationCapability(t *testing.T) {
	// Arrange: a nil ElicitationHandler means the client's InitializeParams
	// never declares elicitation capability (design doc 6.4章) - calling a
	// destructive tool would only ever fail once the confirmation
	// InputRequest reached this client, so protomcp must hide it from
	// tools/list up front rather than let the LLM attempt and fail.
	cs := connectTestServer(t, &fakeConn{}, nil)

	// Act
	tools := listToolNames(t, cs)

	// Assert
	if _, ok := tools["widget_delete_widget"]; ok {
		t.Error(`tool "widget_delete_widget" (destructive) must be hidden from tools/list for a client without elicitation capability`)
	}
	if _, ok := tools["widget_get_widget"]; !ok {
		t.Error(`tool "widget_get_widget" (read-only, non-destructive) must remain visible regardless of elicitation capability`)
	}
}

func TestRegisterAll_invokesNonDestructiveRPCAndReturnsProtoNamedJSON(t *testing.T) {
	// Arrange: schema.go names properties after proto field names
	// (snake_case), so the response JSON must use the same convention
	// (protojson.MarshalOptions{UseProtoNames: true}) rather than its
	// camelCase default - otherwise a caller matching the tool's declared
	// input schema would see differently-cased keys in the output.
	cc := &fakeConn{reply: &testpb.GetWidgetResponse{WidgetId: "w1"}}
	cs := connectTestServer(t, cc, nil)

	// Act
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "widget_get_widget",
		Arguments: map[string]any{"widget_id": "w1"},
	})

	// Assert
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.IsError {
		t.Fatalf("result.IsError = true, content: %+v", result.Content)
	}
	if want := "/protomcptest.v1.WidgetService/GetWidget"; cc.invokedMethod != want {
		t.Errorf("invoked method = %q, want %q", cc.invokedMethod, want)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T, want *mcp.TextContent", result.Content[0])
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(text.Text), &body); err != nil {
		t.Fatalf("unmarshal result text: %v", err)
	}
	if body["widget_id"] != "w1" {
		t.Errorf("result body = %v, want widget_id=w1 (proto field name, not camelCase)", body)
	}
}

func TestRegisterAll_rpcFailureReturnsToolErrorResultWithCodeAndServerMessage(t *testing.T) {
	// Arrange: a gRPC failure must reach the model as an isError result
	// ("Code: message"), not a JSON-RPC protocol error some clients drop.
	cc := &fakeConn{err: status.Error(codes.NotFound, "widget w1 not found")}
	cs := connectTestServer(t, cc, nil)

	// Act
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "widget_get_widget",
		Arguments: map[string]any{"widget_id": "w1"},
	})

	// Assert
	if err != nil {
		t.Fatalf("CallTool returned a protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatalf("result.IsError = false, want true")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] = %T, want *mcp.TextContent", result.Content[0])
	}
	if want := "NotFound: widget w1 not found"; text.Text != want {
		t.Errorf("text = %q, want %q", text.Text, want)
	}
}

func TestRegisterAll_destructiveRPCConfirmedProceedsToInvokeRPC(t *testing.T) {
	// Arrange: the client's ElicitationHandler simulates the user accepting
	// and re-typing the confirm_field value (ADR-0033 Decision 3).
	cc := &fakeConn{reply: &testpb.DeleteWidgetResponse{}}
	elicit := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{confirmationField: "w1"}}, nil
	}
	cs := connectTestServer(t, cc, elicit)

	// Act
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "widget_delete_widget",
		Arguments: map[string]any{"widget_id": "w1"},
	})

	// Assert
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if result.IsError {
		t.Fatalf("result.IsError = true, content: %+v", result.Content)
	}
	if want := "/protomcptest.v1.WidgetService/DeleteWidget"; cc.invokedMethod != want {
		t.Errorf("invoked method = %q, want %q (RPC must run after confirmation)", cc.invokedMethod, want)
	}
}

func TestRegisterAll_destructiveRPCDeclinedNeverInvokesRPC(t *testing.T) {
	// Arrange
	cc := &fakeConn{reply: &testpb.DeleteWidgetResponse{}}
	elicit := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	}
	cs := connectTestServer(t, cc, elicit)

	// Act
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "widget_delete_widget",
		Arguments: map[string]any{"widget_id": "w1"},
	})

	// Assert: a declined confirmation is surfaced as a tool-level error the
	// calling LLM can see and react to (design doc 6.2章's sketch), not a
	// protocol-level failure.
	if err != nil {
		t.Fatalf("CallTool returned a protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("result.IsError = false, want true for a declined confirmation")
	}
	if cc.invokedMethod != "" {
		t.Errorf("invoked method = %q, want empty - the RPC must not run when declined", cc.invokedMethod)
	}
}

func TestRegisterAll_audienceTenantExcludesOperatorOnlyTools(t *testing.T) {
	// Arrange & Act: ADR-0036 - a Tenant-facing listener must never
	// register (or even reveal via tools/list) an operator_only=true RPC.
	unusedElicit := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, errors.New("not expected to be called")
	}
	cs := connectTestServerWithAudience(t, &fakeConn{}, unusedElicit, AudienceTenant)
	tools := listToolNames(t, cs)

	// Assert
	if _, ok := tools["widget_operator_widget_op"]; ok {
		t.Error(`tool "widget_operator_widget_op" (operator_only=true) must not be registered for AudienceTenant`)
	}
	if _, ok := tools["widget_get_widget"]; !ok {
		t.Error(`tool "widget_get_widget" (operator_only=false) must still be registered for AudienceTenant`)
	}
}

func TestRegisterAll_audienceOperatorIncludesOperatorOnlyAndTenantTools(t *testing.T) {
	// Arrange & Act: ADR-0036 - an Operator-facing listener registers both
	// Tenant and Operator tools.
	unusedElicit := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, errors.New("not expected to be called")
	}
	cs := connectTestServerWithAudience(t, &fakeConn{}, unusedElicit, AudienceOperator)
	tools := listToolNames(t, cs)

	// Assert
	if _, ok := tools["widget_operator_widget_op"]; !ok {
		t.Error(`tool "widget_operator_widget_op" (operator_only=true) must be registered for AudienceOperator`)
	}
	if _, ok := tools["widget_get_widget"]; !ok {
		t.Error(`tool "widget_get_widget" (operator_only=false) must still be registered for AudienceOperator`)
	}
}

func TestRegisterAll_detectsDuplicateToolNameAcrossServices(t *testing.T) {
	// Arrange: design doc 6.3章 - two different RPCs (from two different,
	// otherwise unrelated services/files) that mechanically or via
	// name_override resolve to the same tool name must be rejected, not
	// silently let the second registration clobber the first.
	files := buildCollidingRegistry(t)
	server := mcp.NewServer(&mcp.Implementation{Name: "test-mcp-adapter", Version: "0.0.1"}, nil)

	// Act
	err := RegisterAll(server, &fakeConn{}, files, AudienceTenant)

	// Assert
	if err == nil {
		t.Fatal("expected a name collision across services to be rejected")
	}
}

func TestRegisterAll_rejectsToolWithEmptyDescription(t *testing.T) {
	// Arrange: a tool-annotated RPC whose ToolOptions carries no description
	// (the gap prompt-audit 2026-09-24 found - every MCP tool description
	// used to silently fall back to the RPC's raw FullName instead). This
	// must be rejected at registration time rather than exposed to a
	// calling LLM with no usage guidance.
	files := buildMissingDescriptionRegistry(t)
	server := mcp.NewServer(&mcp.Implementation{Name: "test-mcp-adapter", Version: "0.0.1"}, nil)

	// Act
	err := RegisterAll(server, &fakeConn{}, files, AudienceTenant)

	// Assert
	if err == nil {
		t.Fatal("expected a tool with an empty description to be rejected")
	}
}

// buildMissingDescriptionRegistry constructs a single minimal, self-contained
// proto file (via protodesc, not a committed .proto source) whose sole RPC
// opts into (paas.mcp.v1.tool) without setting description.
func buildMissingDescriptionRegistry(t *testing.T) *protoregistry.Files {
	t.Helper()

	descriptorFDP := protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto)
	annotationsFDP := protodesc.ToFileDescriptorProto(mcpv1.File_paas_mcp_v1_annotations_proto)

	methodOpts := &descriptorpb.MethodOptions{}
	proto.SetExtension(methodOpts, mcpv1.E_Tool, &mcpv1.ToolOptions{})
	fileFDP := &descriptorpb.FileDescriptorProto{
		Name:       new("nodescriptiontest.proto"),
		Package:    new("nodescriptiontest.v1"),
		Syntax:     new("proto3"),
		Dependency: []string{"paas/mcp/v1/annotations.proto"},
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: new("EmptyMsg")},
		},
		Service: []*descriptorpb.ServiceDescriptorProto{
			{
				Name: new("NoDescriptionService"),
				Method: []*descriptorpb.MethodDescriptorProto{
					{
						Name:       new("NoDescriptionMethod"),
						InputType:  new(".nodescriptiontest.v1.EmptyMsg"),
						OutputType: new(".nodescriptiontest.v1.EmptyMsg"),
						Options:    methodOpts,
					},
				},
			},
		},
	}

	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{
		File: []*descriptorpb.FileDescriptorProto{descriptorFDP, annotationsFDP, fileFDP},
	})
	if err != nil {
		t.Fatalf("protodesc.NewFiles: %v", err)
	}
	return files
}

// buildCollidingRegistry constructs two minimal, self-contained proto files
// (via protodesc, not committed .proto sources - these exist only to
// trigger the collision this one test checks for) whose sole RPCs both use
// name_override to resolve to the identical tool name "dup_tool".
func buildCollidingRegistry(t *testing.T) *protoregistry.Files {
	t.Helper()

	// annotations.proto imports google/protobuf/descriptor.proto, so a
	// self-contained protodesc.NewFiles call needs that file's descriptor
	// too - protoregistry.GlobalFiles (used everywhere else in these
	// tests) already has it, but this test deliberately builds an isolated
	// registry instead of using the global one.
	descriptorFDP := protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto)
	annotationsFDP := protodesc.ToFileDescriptorProto(mcpv1.File_paas_mcp_v1_annotations_proto)

	newFile := func(fileName, pkg, serviceName, methodName string) *descriptorpb.FileDescriptorProto {
		msgName := methodName + "Empty"
		methodOpts := &descriptorpb.MethodOptions{}
		proto.SetExtension(methodOpts, mcpv1.E_Tool, &mcpv1.ToolOptions{NameOverride: "dup_tool"})
		return &descriptorpb.FileDescriptorProto{
			Name:       new(fileName),
			Package:    new(pkg),
			Syntax:     new("proto3"),
			Dependency: []string{"paas/mcp/v1/annotations.proto"},
			MessageType: []*descriptorpb.DescriptorProto{
				{Name: new(msgName)},
			},
			Service: []*descriptorpb.ServiceDescriptorProto{
				{
					Name: new(serviceName),
					Method: []*descriptorpb.MethodDescriptorProto{
						{
							Name:       new(methodName),
							InputType:  new("." + pkg + "." + msgName),
							OutputType: new("." + pkg + "." + msgName),
							Options:    methodOpts,
						},
					},
				},
			},
		}
	}

	fileA := newFile("collisiontest_a.proto", "collisiontest.a", "ServiceA", "MethodA")
	fileB := newFile("collisiontest_b.proto", "collisiontest.b", "ServiceB", "MethodB")

	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{
		File: []*descriptorpb.FileDescriptorProto{descriptorFDP, annotationsFDP, fileA, fileB},
	})
	if err != nil {
		t.Fatalf("protodesc.NewFiles: %v", err)
	}
	return files
}

func TestRegisterAll_toolsListIncludesRequiredAndConfirmField(t *testing.T) {
	// Arrange
	cs := connectTestServer(t, &fakeConn{reply: &testpb.DeleteWidgetResponse{}}, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept"}, nil
	})

	// Act
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	// Assert: the destructive tool's confirm_field is required even though
	// the proto does not mark it.
	for _, tool := range list.Tools {
		if tool.Name != "widget_delete_widget" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		if !strings.Contains(string(raw), `"required":["widget_id"]`) {
			t.Errorf("widget_delete_widget schema = %s, want required widget_id", raw)
		}
		return
	}
	t.Fatal("widget_delete_widget not listed")
}

func TestRegisterAll_missingRequiredArgumentReturnsToolError(t *testing.T) {
	// Arrange
	cc := &fakeConn{reply: &testpb.GetWidgetResponse{}}
	cs := connectTestServer(t, cc, nil)

	// Act
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "widget_get_widget", Arguments: map[string]any{}})

	// Assert
	if err != nil {
		t.Fatalf("CallTool returned a protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("IsError = false, want true when a required argument is missing")
	}
	if cc.invokedMethod != "" {
		t.Errorf("RPC invoked (%q) although widget_id was missing", cc.invokedMethod)
	}
}

func capturedConfirmation(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	var msg string
	elicit := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		msg = req.Params.Message
		return &mcp.ElicitResult{Action: "decline"}, nil
	}
	cs := connectTestServer(t, &fakeConn{reply: &testpb.DeleteWidgetResponse{}}, elicit)
	if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args}); err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return msg
}

func TestConfirmationMessage_isEnglishAndHidesTheValueToRetype(t *testing.T) {
	// Act
	msg := capturedConfirmation(t, "widget_delete_widget", map[string]any{"widget_id": "secret-w1"})

	// Assert
	if strings.Contains(msg, "secret-w1") {
		t.Errorf("message %q must not contain the value the user has to retype", msg)
	}
	if !strings.Contains(msg, "cannot be undone") || !strings.Contains(msg, "widget_id") {
		t.Errorf("message %q should say the call cannot be undone and name widget_id", msg)
	}
	if strings.Contains(msg, "取り消せ") {
		t.Errorf("message %q must be English", msg)
	}
}

func TestConfirmationMessage_recoverableToolDoesNotClaimIrreversible(t *testing.T) {
	// Act
	msg := capturedConfirmation(t, "widget_archive_widget", map[string]any{"widget_id": "w1"})

	// Assert
	if msg == "" {
		t.Fatal("no confirmation message captured; tool name derivation changed?")
	}
	if strings.Contains(msg, "cannot be undone") {
		t.Errorf("message %q must not say a recoverable call cannot be undone", msg)
	}
	if !strings.Contains(msg, "can be restored") {
		t.Errorf("message %q should say the result can be restored", msg)
	}
}
