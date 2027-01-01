package protomcp

import (
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// confirmationField is the RequestedSchema property name the confirmation
// form asks the user to fill in with the value they are confirming.
const confirmationField = "confirmation"

// unconfirmedError tells the caller how to proceed. A client running with no
// person at it cancels confirmations by itself, so the answer is not proof that
// somebody refused.
func unconfirmedError(action string) error {
	return fmt.Errorf("protomcp: the confirmation was not given (the client answered %q). Nothing was changed. "+
		"This may not be a person's decision: a client with no user present answers confirmations automatically. "+
		"Do not retry; report the resources that are left so that a person can delete them with the minerva CLI or the Web Console", action)
}

// ConfirmDestructive guards a destructive tool call behind a confirmation
// step (ADR-0033 Decision 3), implemented as an MCP protocol 2026-07-28
// multi round-trip request (SEP-2322; see the Implementation Note on
// ADR-0033 - a direct synchronous session.Elicit() call, as originally
// designed, is rejected by the go-sdk at this protocol version with
// "cannot be sent while serving a request... return an InputRequests map
// instead").
//
// Every tool call - including the retry the SDK's multi-round-trip
// middleware performs automatically after the user answers - passes
// through here with the *same* original req.Params.Arguments, so
// expectedValue (derived from those arguments by the caller) is identical
// on both invocations without needing req.Params.RequestState to carry
// anything.
//
// On the first invocation (no response yet in req.Params.InputResponses
// for requestID), it returns a non-nil *mcp.CallToolResult carrying the
// confirmation form as an InputRequest; the caller (protomcp's per-RPC tool
// handler) must return this value immediately, unmodified, as the tool
// call's result. The SDK resolves it (via the client's own elicitation
// handler, or - for pre-2026-07-28 clients - the server calling
// ServerSession.Elicit directly) and reinvokes the handler with
// InputResponses populated.
//
// On that second invocation, it validates the response: (nil, nil) means
// the user accepted and re-typed expectedValue, so the caller may proceed
// with the real RPC; a non-nil error means the user declined, cancelled, or
// mistyped the confirmation, and the caller must not perform the RPC.
func ConfirmDestructive(req *mcp.CallToolRequest, requestID, message, expectedValue string) (*mcp.CallToolResult, error) {
	resp, ok := req.Params.InputResponses[requestID]
	if !ok {
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{
				requestID: &mcp.ElicitParams{
					Message: message,
					RequestedSchema: &jsonschema.Schema{
						Type: "object",
						Properties: map[string]*jsonschema.Schema{
							confirmationField: {Type: "string"},
						},
						Required: []string{confirmationField},
					},
				},
			},
		}, nil
	}

	elicitResult, ok := resp.(*mcp.ElicitResult)
	if !ok {
		return nil, fmt.Errorf("protomcp: unexpected input response type %T for %q", resp, requestID)
	}

	switch elicitResult.Action {
	case "accept":
	case "decline", "cancel":
		return nil, unconfirmedError(elicitResult.Action)
	default:
		return nil, fmt.Errorf("protomcp: unrecognized elicitation action %q", elicitResult.Action)
	}

	got, _ := elicitResult.Content[confirmationField].(string)
	if got != expectedValue {
		return nil, fmt.Errorf("protomcp: confirmation value mismatch: got %q, want %q", got, expectedValue)
	}
	return nil, nil
}
