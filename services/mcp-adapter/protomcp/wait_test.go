package protomcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	mcpv1 "github.com/lon9/minerva/proto/paas/mcp/v1"
)

// scriptedConn answers each unary call with the next response (or error) of the
// script, repeating the last one.
type scriptedConn struct {
	grpc.ClientConnInterface

	script []any // proto.Message or error
	calls  int
}

func (c *scriptedConn) Invoke(_ context.Context, _ string, _, reply any, _ ...grpc.CallOption) error {
	step := c.script[min(c.calls, len(c.script)-1)]
	c.calls++
	if err, ok := step.(error); ok {
		return err
	}
	raw, err := proto.Marshal(step.(proto.Message))
	if err != nil {
		return err
	}
	return proto.Unmarshal(raw, reply.(proto.Message))
}

func build(phase commonv1.ResourcePhase, reason string) *buildv1.Build {
	return &buildv1.Build{BuildId: "bld-1", Status: &commonv1.ResourceStatus{Phase: phase, Reason: reason}}
}

const (
	inProgress = commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	available  = commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
)

// waitSession connects a client to a server holding the Build and Database
// tools over conn, polling every millisecond.
func waitSession(t *testing.T, conn grpc.ClientConnInterface) *mcp.ClientSession {
	t.Helper()
	previous := waitInterval
	waitInterval = time.Millisecond
	t.Cleanup(func() { waitInterval = previous })

	files := new(protoregistry.Files)
	for _, fd := range []protoreflect.FileDescriptor{buildv1.File_paas_build_v1_build_proto, databasev1.File_paas_database_v1_database_proto} {
		if err := files.RegisterFile(fd); err != nil {
			t.Fatalf("register %s: %v", fd.Path(), err)
		}
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	if err := RegisterAll(server, conn, files, AudienceTenant); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0.0.1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

type waitResponse struct {
	Outcome  string          `json:"outcome"`
	Resource json.RawMessage `json:"resource"`
}

func callWait(t *testing.T, cs *mcp.ClientSession, args map[string]any) (*mcp.CallToolResult, waitResponse, string) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "wait_for_resource", Arguments: args})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	var out waitResponse
	if !res.IsError {
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("result %q: %v", text, err)
		}
	}
	return res, out, text
}

func getBuildArgs(extra map[string]any) map[string]any {
	args := map[string]any{
		"tool":      "build_get_build",
		"arguments": map[string]any{"project_id": "p", "environment_id": "e", "build_id": "bld-1"},
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func TestWaitForResource_outcomes(t *testing.T) {
	cases := map[string]struct {
		script    []any
		timeout   int
		want      string
		wantCalls int // 0: not checked
		inBody    string
	}{
		"returns once settled": {
			script: []any{build(inProgress, "Pending"), build(inProgress, "Running"), build(available, "Succeeded")},
			want:   "SETTLED", wantCalls: 3, inBody: "Succeeded",
		},
		"returns the last state when time runs out": {
			script: []any{build(inProgress, "Running")}, timeout: 1,
			want: "TIMED_OUT", inBody: "Running",
		},
		"stops where only the caller can move it on": {
			script: []any{build(inProgress, "AwaitingPromotion")},
			want:   "BLOCKED", wantCalls: 1, inBody: "AwaitingPromotion",
		},
		"stops on an environment that waits for its first workload": {
			script: []any{build(inProgress, "AwaitingProvisioning")},
			want:   "BLOCKED", wantCalls: 1, inBody: "AwaitingProvisioning",
		},
		"stops on an environment no enabled service can fill": {
			script: []any{build(inProgress, "NoWorkloadServiceEnabled")},
			want:   "BLOCKED", wantCalls: 1, inBody: "NoWorkloadServiceEnabled",
		},
		"stops on a reason the user has to fix": {
			script: []any{build(inProgress, "ImagePullFailed")},
			want:   "BLOCKED", wantCalls: 1, inBody: "ImagePullFailed",
		},
		"reports a resource that disappeared while waiting": {
			script: []any{build(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeleteRequested"), status.Error(codes.NotFound, "no build")},
			want:   "GONE", wantCalls: 2, inBody: "DeleteRequested",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{script: tc.script}
			cs := waitSession(t, conn)
			extra := map[string]any{}
			if tc.timeout != 0 {
				extra["timeout_seconds"] = tc.timeout
			}

			res, out, text := callWait(t, cs, getBuildArgs(extra))

			if res.IsError || out.Outcome != tc.want {
				t.Fatalf("result = %q (isError=%v), want outcome %s", text, res.IsError, tc.want)
			}
			if tc.wantCalls != 0 && conn.calls != tc.wantCalls {
				t.Errorf("calls = %d, want %d", conn.calls, tc.wantCalls)
			}
			if !strings.Contains(string(out.Resource), tc.inBody) {
				t.Errorf("resource = %s, want it to contain %q", out.Resource, tc.inBody)
			}
		})
	}
}

// Database carries its phase in its own status message (ADR-0136 decision 9).
func TestWaitForResource_readsAStatusThatCarriesAPhase(t *testing.T) {
	conn := &scriptedConn{script: []any{
		&databasev1.Database{Status: &databasev1.DatabaseStatus{Phase: inProgress, Reason: "Provisioning"}},
		&databasev1.Database{Status: &databasev1.DatabaseStatus{Phase: available}},
	}}
	cs := waitSession(t, conn)

	_, out, text := callWait(t, cs, map[string]any{
		"tool":      "database_get_database",
		"arguments": map[string]any{"project_id": "p", "environment_id": "e", "database_id": "d"},
	})

	if out.Outcome != "SETTLED" || conn.calls != 2 {
		t.Fatalf("result = %q after %d calls, want SETTLED after 2", text, conn.calls)
	}
}

func TestWaitForResource_errors(t *testing.T) {
	cases := map[string]struct {
		args   map[string]any
		script []any
		want   string
	}{
		"a tool that reports no status": {
			args: map[string]any{"tool": "build_get_build_logs", "arguments": map[string]any{}},
			want: "build_get_build_logs",
		},
		"missing arguments of the Get tool": {
			args: map[string]any{"tool": "build_get_build", "arguments": map[string]any{"project_id": "p"}},
			want: "environment_id",
		},
		"a resource that does not exist": {
			args: getBuildArgs(nil), script: []any{status.Error(codes.NotFound, "no build")},
			want: "NotFound",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.script == nil {
				tc.script = []any{build(available, "Succeeded")}
			}
			cs := waitSession(t, &scriptedConn{script: tc.script})

			res, _, text := callWait(t, cs, tc.args)

			if !res.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("result = %q (isError=%v), want an error naming %q", text, res.IsError, tc.want)
			}
		})
	}
}

// A read that failed for a moment does not end the wait; a failure that
// repeating cannot fix, or that asks the caller to slow down, ends it at once.
func TestWaitForResource_keepsWaitingThroughATransientFailure(t *testing.T) {
	stalled := status.Error(codes.Unavailable, "backend unavailable")
	cases := map[string]struct {
		script      []any
		timeout     int
		wantOutcome string
		wantError   string
		wantCalls   int // 0: not checked
	}{
		"settles after failures": {
			script:      []any{build(inProgress, "Running"), stalled, status.Error(codes.DeadlineExceeded, "slow"), build(available, "Succeeded")},
			wantOutcome: "SETTLED", wantCalls: 4,
		},
		// A server that noticed the deadline first answers Canceled.
		"cancelled by the server": {
			script:      []any{build(inProgress, "Running"), status.Error(codes.Canceled, "request cancelled"), build(available, "Succeeded")},
			wantOutcome: "SETTLED", wantCalls: 3,
		},
		"only cancelled by the server until time runs out": {
			script: []any{status.Error(codes.Canceled, "request cancelled")}, timeout: 1,
			wantError: "call this again",
		},
		"failure on the first read": {
			script:      []any{stalled, build(available, "Succeeded")},
			wantOutcome: "SETTLED", wantCalls: 2,
		},
		"still failing when time runs out returns the failure, not the old state": {
			script: []any{build(inProgress, "Running"), stalled}, timeout: 1,
			wantError: "Unavailable",
		},
		"never read": {
			script: []any{stalled}, timeout: 1,
			wantError: "Unavailable",
		},
		"rate limited": {
			script:    []any{build(inProgress, "Running"), status.Error(codes.ResourceExhausted, "too many calls"), build(available, "")},
			wantError: "ResourceExhausted", wantCalls: 2,
		},
		"permission lost": {
			script:    []any{status.Error(codes.PermissionDenied, "no"), build(available, "")},
			wantError: "PermissionDenied", wantCalls: 1,
		},
		"a server fault": {
			script:    []any{status.Error(codes.Internal, "internal error"), build(available, "")},
			wantError: "Internal", wantCalls: 1,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{script: tc.script}
			cs := waitSession(t, conn)
			extra := map[string]any{}
			if tc.timeout != 0 {
				extra["timeout_seconds"] = tc.timeout
			}

			res, out, text := callWait(t, cs, getBuildArgs(extra))

			switch {
			case tc.wantError != "" && (!res.IsError || !strings.Contains(text, tc.wantError)):
				t.Errorf("result = %q (isError=%v), want an error naming %s", text, res.IsError, tc.wantError)
			case tc.wantError == "" && (res.IsError || out.Outcome != tc.wantOutcome):
				t.Errorf("result = %q (isError=%v), want outcome %s", text, res.IsError, tc.wantOutcome)
			}
			if tc.wantCalls != 0 && conn.calls != tc.wantCalls {
				t.Errorf("calls = %d, want %d", conn.calls, tc.wantCalls)
			}
		})
	}
}

func TestWaitForResource_isAdvertisedAsAReadOnlyToolListingTheGetTools(t *testing.T) {
	cs := waitSession(t, &scriptedConn{script: []any{build(available, "")}})

	list, err := cs.ListTools(t.Context(), nil)

	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "wait_for_resource" {
			continue
		}
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("ReadOnlyHint = false, want true")
		}
		schema, _ := json.Marshal(tool.InputSchema)
		for _, want := range []string{`"build_get_build"`, `"database_get_database"`} {
			if !strings.Contains(string(schema), want) {
				t.Errorf("schema %s does not list %s", schema, want)
			}
		}
		if strings.Contains(string(schema), "build_get_build_logs") {
			t.Errorf("schema lists a tool without a status: %s", schema)
		}
		return
	}
	t.Fatal("wait_for_resource is not registered")
}

// server.AddTool silently replaces a tool of the same name, so an RPC resolving
// to the hand-written tool's name must fail instead.
func TestResolveTools_refusesAnRPCNamedLikeTheWaitTool(t *testing.T) {
	annotations := protodesc.ToFileDescriptorProto(mcpv1.File_paas_mcp_v1_annotations_proto)
	methodOpts := &descriptorpb.MethodOptions{}
	proto.SetExtension(methodOpts, mcpv1.E_Tool, &mcpv1.ToolOptions{NameOverride: "wait_for_resource", Description: "d"})
	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		protodesc.ToFileDescriptorProto(descriptorpb.File_google_protobuf_descriptor_proto),
		annotations,
		{
			Name: new("waitname.proto"), Package: new("waitname.v1"), Syntax: new("proto3"),
			Dependency:  []string{"paas/mcp/v1/annotations.proto"},
			MessageType: []*descriptorpb.DescriptorProto{{Name: new("Empty")}},
			Service: []*descriptorpb.ServiceDescriptorProto{{Name: new("S"), Method: []*descriptorpb.MethodDescriptorProto{{
				Name: new("M"), InputType: new(".waitname.v1.Empty"), OutputType: new(".waitname.v1.Empty"), Options: methodOpts,
			}}}},
		},
	}})
	if err != nil {
		t.Fatalf("protodesc.NewFiles: %v", err)
	}

	_, err = ResolveTools(files, AudienceTenant)

	if err == nil || !strings.Contains(err.Error(), "wait_for_resource") {
		t.Errorf("ResolveTools error = %v, want one naming the reserved tool name", err)
	}
}

// The wait's deadline reaches the server too, which may answer that it passed
// before the wait's own timer fires. That read says nothing new: the wait is
// simply over.
func TestWaitForResource_serverNoticesTheEndOfTheWaitFirst(t *testing.T) {
	over := status.Error(codes.DeadlineExceeded, "build: request deadline exceeded")
	cases := map[string]struct {
		script    []any
		interval  time.Duration
		wantError string
	}{
		"returns the last state": {
			script:   []any{build(inProgress, "Running"), over},
			interval: 600 * time.Millisecond,
		},
		"keeps an earlier failure": {
			script:    []any{build(inProgress, "Running"), status.Error(codes.Unavailable, "backend unavailable"), over},
			interval:  400 * time.Millisecond,
			wantError: "Unavailable",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{script: tc.script}
			cs := waitSession(t, conn)
			waitInterval = tc.interval

			res, out, text := callWait(t, cs, getBuildArgs(map[string]any{"timeout_seconds": 1}))

			switch {
			case tc.wantError != "" && (!res.IsError || !strings.Contains(text, tc.wantError)):
				t.Errorf("result = %q (isError=%v), want an error naming %s", text, res.IsError, tc.wantError)
			case tc.wantError == "" && (res.IsError || out.Outcome != "TIMED_OUT"):
				t.Errorf("result = %q (isError=%v), want TIMED_OUT", text, res.IsError)
			}
		})
	}
}
