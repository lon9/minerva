package ai

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/llm"
)

type emptySession struct{}

func (emptySession) Tools() []llm.ToolDefinition                                  { return nil }
func (emptySession) Close() error                                                 { return nil }
func (emptySession) Run(context.Context, string, json.RawMessage) (string, error) { return "", nil }

// NewDesignToolboxForTest returns the design toolbox over an empty MCP session.
func NewDesignToolboxForTest() *designToolbox {
	return newDesignToolbox(emptySession{}, nil, "tok", "p", "")
}
