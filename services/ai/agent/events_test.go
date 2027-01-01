package agent

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/llm"
)

func TestRun_reportsToolCallsAndResultsToOnEvent(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 1}, toolCall("c1", "GetBuild"), toolCall("c2", "DeleteApplication")),
		final("answer", llm.Usage{InputTokens: 1}),
	}}
	cfg := newConfig(client, &recordingRunner{result: "ok"})
	var events []Event
	cfg.OnEvent = func(e Event) { events = append(events, e) }

	// Act
	if _, err := Run(context.Background(), cfg, userMsg("why")); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Assert
	want := []Event{
		{Kind: EventToolCall, Tool: "GetBuild"},
		{Kind: EventToolResult, Tool: "GetBuild"},
		{Kind: EventToolCall, Tool: "DeleteApplication"},
		{Kind: EventToolResult, Tool: "DeleteApplication", IsError: true},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %+v, want %+v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
}

func TestRun_reportsAssistantTextBeforeToolsRun(t *testing.T) {
	// Arrange
	first := toolUse(llm.Usage{InputTokens: 1}, toolCall("c1", "GetBuild"))
	first.Text = "let me look"
	client := &scriptedClient{responses: []*llm.Response{first, final("done", llm.Usage{InputTokens: 1})}}
	cfg := newConfig(client, &recordingRunner{result: "ok"})
	var kinds []EventKind
	cfg.OnEvent = func(e Event) { kinds = append(kinds, e.Kind) }

	// Act
	if _, err := Run(context.Background(), cfg, userMsg("why")); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Assert: text, call, result for step one; the final answer is the Result, not an event.
	want := []EventKind{EventText, EventToolCall, EventToolResult}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("kind %d = %v, want %v", i, kinds[i], want[i])
		}
	}
}
