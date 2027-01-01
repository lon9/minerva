package protomcp

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestConfirmDestructive_UnansweredConfirmationSaysWhatToDoNext(t *testing.T) {
	for _, action := range []string{"cancel", "decline"} {
		t.Run(action, func(t *testing.T) {
			// Arrange
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				InputResponses: mcp.InputResponseMap{"confirm": &mcp.ElicitResult{Action: action}},
			}}

			// Act
			_, err := ConfirmDestructive(req, "confirm", "delete?", "widget-1")

			// Assert
			if err == nil {
				t.Fatal("expected the call to be refused")
			}
			for _, want := range []string{action, "Nothing was changed", "automatically", "Do not retry", "Web Console"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("message %q does not mention %q", err, want)
				}
			}
		})
	}
}
