package protomcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	resourcestatus "github.com/lon9/minerva/sdk/go/status"
)

const (
	waitToolName = "wait_for_resource"
	// maxWaitSeconds keeps one call below the request timeout MCP clients
	// apply by default (60s in the TypeScript SDK). A longer wait is several
	// calls.
	maxWaitSeconds = 50

	outcomeSettled  = "SETTLED"
	outcomeBlocked  = "BLOCKED"
	outcomeGone     = "GONE"
	outcomeTimedOut = "TIMED_OUT"

	waitToolDescription = "Waits until a resource stops changing. Use this instead of calling a get tool repeatedly, " +
		"for example after starting a build or release or creating a database. " +
		"Pass the get tool's name as tool and its arguments as arguments. " +
		"The result holds the resource and an outcome: SETTLED (status.phase is AVAILABLE, FAILED, STOPPED or DELETED; read it), " +
		"BLOCKED (it will not move on by itself: a release awaiting promotion, a new environment that waits for its " +
		"first workload, a failing container, or a deletion that is refused or waits for an operator; " +
		"read status.reason and status.message), " +
		"GONE (deleted while waiting) or TIMED_OUT (still changing: call this again). " +
		"A read that fails for a moment is repeated; an error means it kept failing until the time ran out, or cannot be repaired by reading again."
)

// callerStepReasons are the in-progress reasons that wait for the caller's own next step: a
// Release to promote (ADR-0136 decision 6), or the first workload of a new Environment. The
// SDKs do not treat them as failures, so they are not part of status.Blocked.
var callerStepReasons = map[string]bool{
	"AwaitingPromotion":        true,
	"AwaitingProvisioning":     true,
	"NoWorkloadServiceEnabled": true,
}

// waitInterval is how long a wait sleeps between two reads. Tests shorten it.
var waitInterval = 2 * time.Second

// statusFieldOf returns the field of md holding the resource's status: a
// message named status with the common phase and a reason (ADR-0136). It
// returns nil when md reports no status, so the resource cannot be waited for.
func statusFieldOf(md protoreflect.MessageDescriptor) protoreflect.FieldDescriptor {
	field := md.Fields().ByName("status")
	if field == nil || field.Kind() != protoreflect.MessageKind || field.IsList() {
		return nil
	}
	phase := field.Message().Fields().ByName("phase")
	reason := field.Message().Fields().ByName("reason")
	if phase == nil || phase.Kind() != protoreflect.EnumKind || reason == nil ||
		phase.Enum().FullName() != commonv1.ResourcePhase(0).Descriptor().FullName() {
		return nil
	}
	return field
}

// waitableEntries returns the Get tools among entries whose response carries a
// status.
func waitableEntries(entries []toolEntry) []toolEntry {
	var waitable []toolEntry
	for _, e := range entries {
		if strings.HasPrefix(string(e.method.Name()), "Get") && !e.opts.GetDestructive() && statusFieldOf(e.method.Output()) != nil {
			waitable = append(waitable, e)
		}
	}
	return waitable
}

func waitInputSchema(waitable []toolEntry) map[string]any {
	names := make([]string, 0, len(waitable))
	for _, e := range waitable {
		names = append(names, e.name)
	}
	slices.Sort(names)
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tool":      map[string]any{"type": "string", "enum": names, "description": "The get tool that reads the resource."},
			"arguments": map[string]any{"type": "object", "description": "That get tool's arguments."},
			"timeout_seconds": map[string]any{
				"type": "integer", "minimum": 1, "maximum": maxWaitSeconds,
				"description": fmt.Sprintf("How long to wait before returning TIMED_OUT. Defaults to %d.", maxWaitSeconds),
			},
		},
		"required": []string{"tool", "arguments"},
	}
}

// registerWaitTool adds wait_for_resource over the waitable tools of entries.
func registerWaitTool(server *mcp.Server, cc grpc.ClientConnInterface, entries []toolEntry) {
	waitable := waitableEntries(entries)
	if len(waitable) == 0 {
		return
	}
	notDestructive := false
	server.AddTool(&mcp.Tool{
		Name:        waitToolName,
		Description: waitToolDescription,
		InputSchema: waitInputSchema(waitable),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &notDestructive},
	}, waitHandler(cc, waitable))
}

func waitHandler(cc grpc.ClientConnInterface, waitable []toolEntry) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Tool           string          `json:"tool"`
			Arguments      json.RawMessage `json:"arguments"`
			TimeoutSeconds int             `json:"timeout_seconds"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult(fmt.Errorf("protomcp: invalid arguments for %s: %w", waitToolName, err)), nil
		}
		i := slices.IndexFunc(waitable, func(e toolEntry) bool { return e.name == args.Tool })
		if i < 0 {
			return errorResult(fmt.Errorf("protomcp: %s cannot wait on %q; it reports no status", waitToolName, args.Tool)), nil
		}
		entry := waitable[i]
		reqMsg, err := requestMessage(entry.method, entry.opts, entry.name, args.Arguments)
		if err != nil {
			return errorResult(err), nil
		}
		seconds := args.TimeoutSeconds
		if seconds <= 0 || seconds > maxWaitSeconds {
			seconds = maxWaitSeconds
		}
		return waitFor(ctx, cc, entry.method, reqMsg, time.Duration(seconds)*time.Second)
	}
}

// waitFor reads the resource until it stops changing or timeout passes.
func waitFor(ctx context.Context, cc grpc.ClientConnInterface, method protoreflect.MethodDescriptor, reqMsg *dynamicpb.Message, timeout time.Duration) (*mcp.CallToolResult, error) {
	fullMethod := fmt.Sprintf("/%s/%s", method.Parent().FullName(), method.Name())
	field := statusFieldOf(method.Output())
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var last json.RawMessage
	// failed is the error of the latest read, while reads fail for a reason that may pass.
	var failed error
	for {
		respMsg := dynamicpb.NewMessage(method.Output())
		if err := cc.Invoke(waitCtx, fullMethod, reqMsg, respMsg); err != nil {
			switch {
			case last != nil && status.Code(err) == codes.NotFound:
				return waitResult(outcomeGone, last)
			case ctx.Err() == nil && (waitCtx.Err() != nil || endsTheWait(waitCtx, err)):
				// The wait's own timeout cut this read.
				return timeRanOut(failed, last)
			case status.Code(err) == codes.Canceled && ctx.Err() == nil:
				// The caller is still here, so this is a server that gave up on
				// the read. It is not kept as the failure: an agent reads
				// "cancelled" as a person refusing.
			case !transientRead(err):
				return rpcErrorResult(err), nil
			default:
				failed = err
			}
		} else {
			out, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(respMsg)
			if err != nil {
				return nil, fmt.Errorf("protomcp: marshal %s response: %w", method.Name(), err)
			}
			last = out
			if outcome := outcomeOf(respMsg, field); outcome != "" {
				return waitResult(outcome, last)
			}
			failed = nil
		}
		select {
		case <-waitCtx.Done():
			if err := ctx.Err(); err != nil {
				return errorResult(err), nil
			}
			return timeRanOut(failed, last)
		case <-time.After(waitInterval):
		}
	}
}

// endsTheWait reports whether err is a server saying that the deadline passed
// when no further read fits before the wait's own: the server has the same
// deadline and may notice it first.
func endsTheWait(waitCtx context.Context, err error) bool {
	deadline, ok := waitCtx.Deadline()
	return ok && status.Code(err) == codes.DeadlineExceeded && time.Until(deadline) < waitInterval
}

// timeRanOut is the result of a wait whose time is over. Reads that kept failing
// say nothing about the resource, so TIMED_OUT with the last state read would
// pass a fault off as slow progress.
func timeRanOut(failed error, last json.RawMessage) (*mcp.CallToolResult, error) {
	switch {
	case failed != nil:
		return rpcErrorResult(failed), nil
	case last == nil:
		return errorResult(errors.New("protomcp: the resource could not be read before the wait ran out; call this again")), nil
	}
	return waitResult(outcomeTimedOut, last)
}

// transientRead reports whether reading again can get past err. A rate limit
// (ResourceExhausted) is not one: waiting on would spend more of it.
func transientRead(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		return true
	}
	return false
}

// outcomeOf says why a wait on resp is over, or "" while it should go on.
func outcomeOf(resp *dynamicpb.Message, field protoreflect.FieldDescriptor) string {
	msg := resp.Get(field).Message()
	fields := field.Message().Fields()
	s := &commonv1.ResourceStatus{
		Phase:  commonv1.ResourcePhase(msg.Get(fields.ByName("phase")).Enum()),
		Reason: msg.Get(fields.ByName("reason")).String(),
	}
	switch {
	case resourcestatus.Settled(s):
		return outcomeSettled
	case resourcestatus.Blocked(s),
		s.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS && callerStepReasons[s.GetReason()]:
		return outcomeBlocked
	}
	return ""
}

func waitResult(outcome string, resource json.RawMessage) (*mcp.CallToolResult, error) {
	out, err := json.Marshal(struct {
		Outcome  string          `json:"outcome"`
		Resource json.RawMessage `json:"resource"`
	}{outcome, resource})
	if err != nil {
		return nil, fmt.Errorf("protomcp: marshal %s result: %w", waitToolName, err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil
}
