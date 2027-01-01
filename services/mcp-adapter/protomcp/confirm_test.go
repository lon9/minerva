package protomcp

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newCallToolRequest builds a *mcp.CallToolRequest carrying inputResponses
// (nil on a call's first attempt, populated on the multi-round-trip retry
// the go-sdk's client/server middleware performs automatically per
// SEP-2322 - see the Implementation Note in ADR-0033).
func newCallToolRequest(inputResponses mcp.InputResponseMap) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{
			Name:           "widget_delete_widget",
			InputResponses: inputResponses,
		},
	}
}

func TestConfirmDestructive_firstCallReturnsInputRequestForTheConfirmationForm(t *testing.T) {
	// Arrange: no InputResponses yet - this is the call's first attempt.
	req := newCallToolRequest(nil)

	// Act
	result, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err != nil {
		t.Fatalf("ConfirmDestructive: %v", err)
	}
	if result == nil {
		t.Fatal("result = nil, want a CallToolResult carrying InputRequests")
	}
	ir, ok := result.InputRequests["confirm"]
	if !ok {
		t.Fatal("InputRequests missing \"confirm\"")
	}
	elicit, ok := ir.(*mcp.ElicitParams)
	if !ok {
		t.Fatalf("InputRequests[\"confirm\"] = %T, want *mcp.ElicitParams", ir)
	}
	if elicit.Message != "Delete widget-1?" {
		t.Errorf("Message = %q, want %q", elicit.Message, "Delete widget-1?")
	}
}

func TestConfirmDestructive_retryWithMatchingConfirmationSucceeds(t *testing.T) {
	// Arrange: the retry the SDK's multi-round-trip middleware performs
	// after the user accepted and typed the expected value.
	req := newCallToolRequest(mcp.InputResponseMap{
		"confirm": &mcp.ElicitResult{
			Action:  "accept",
			Content: map[string]any{confirmationField: "widget-1"},
		},
	})

	// Act
	result, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err != nil {
		t.Fatalf("ConfirmDestructive: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %+v, want nil (confirmed, proceed with the RPC)", result)
	}
}

func TestConfirmDestructive_retryWithMismatchedConfirmationFails(t *testing.T) {
	// Arrange
	req := newCallToolRequest(mcp.InputResponseMap{
		"confirm": &mcp.ElicitResult{
			Action:  "accept",
			Content: map[string]any{confirmationField: "wrong-value"},
		},
	})

	// Act
	result, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err == nil {
		t.Fatal("expected a mismatched confirmation value to be rejected")
	}
	if result != nil {
		t.Errorf("result = %+v, want nil on error", result)
	}
}

func TestConfirmDestructive_retryWithDeclineFails(t *testing.T) {
	// Arrange
	req := newCallToolRequest(mcp.InputResponseMap{
		"confirm": &mcp.ElicitResult{Action: "decline"},
	})

	// Act
	_, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err == nil {
		t.Fatal("expected a decline action to be rejected")
	}
}

func TestConfirmDestructive_retryWithCancelFails(t *testing.T) {
	// Arrange
	req := newCallToolRequest(mcp.InputResponseMap{
		"confirm": &mcp.ElicitResult{Action: "cancel"},
	})

	// Act
	_, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err == nil {
		t.Fatal("expected a cancel action to be rejected")
	}
}

func TestConfirmDestructive_retryWithUnexpectedResponseTypeFails(t *testing.T) {
	// Arrange: defensive - InputResponses is keyed by ID across
	// elicitation/sampling request types; a mismatched type here
	// means a server bug or a misbehaving client, not a valid confirmation.
	req := newCallToolRequest(mcp.InputResponseMap{
		// Every InputResponse other than ElicitResult is deprecated (SEP-2577), but one is needed to prove a
		// mismatched type is rejected.
		"confirm": &mcp.CreateMessageResult{}, //nolint:staticcheck
	})

	// Act
	_, err := ConfirmDestructive(req, "confirm", "Delete widget-1?", "widget-1")

	// Assert
	if err == nil {
		t.Fatal("expected an unexpected input response type to be rejected")
	}
}
