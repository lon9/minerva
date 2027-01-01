package agent

// EventKind names a progress notification from a run.
type EventKind int

const (
	// EventText is assistant text that came with tool calls (the final answer
	// is Result.Text, not an event).
	EventText EventKind = iota + 1
	// EventToolCall is emitted before a tool is run (or refused).
	EventToolCall
	// EventToolResult is emitted after a tool call finished.
	EventToolResult
)

// Event is a progress notification. It carries names and flags only, never
// tool arguments or output, so a listener cannot leak masked data.
type Event struct {
	Kind    EventKind
	Text    string // EventText
	Tool    string // EventToolCall, EventToolResult
	IsError bool   // EventToolResult
}

func (c Config) emit(e Event) {
	if c.OnEvent != nil {
		c.OnEvent(e)
	}
}
