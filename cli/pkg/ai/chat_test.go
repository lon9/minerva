package ai_test

import (
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// replyChat answers every request with one tool call/result and a Done whose
// text is "answer-N" for the N-th request; it records the requests it saw.
func replyChat(seen *[]*aiv1.ChatRequest) func(*aiv1.ChatRequest, aiv1.AiService_ChatServer) error {
	return func(r *aiv1.ChatRequest, s aiv1.AiService_ChatServer) error {
		*seen = append(*seen, r)
		for _, ev := range []*aiv1.ChatEvent{
			{Event: &aiv1.ChatEvent_ToolCall{ToolCall: &aiv1.ChatToolCall{Tool: "build_list_builds"}}},
			{Event: &aiv1.ChatEvent_ToolResult{ToolResult: &aiv1.ChatToolResult{Tool: "build_list_builds", IsError: true}}},
			{Event: &aiv1.ChatEvent_Done{Done: &aiv1.ChatDone{Text: "answer-" + string(rune('0'+len(*seen)))}}},
		} {
			if err := s.Send(ev); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestChat_OneShotSendsMessageAndPrintsProgressAndAnswer(t *testing.T) {
	// Arrange
	var seen []*aiv1.ChatRequest
	f, stdout := newTestFactory(t, &mockServer{chat: replyChat(&seen)}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "chat", "--project", "proj-1", "why", "did", "it", "fail?")

	// Assert
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if len(seen) != 1 || seen[0].ProjectId != "proj-1" || len(seen[0].Messages) != 1 ||
		seen[0].Messages[0].Role != aiv1.ChatRole_CHAT_ROLE_USER || seen[0].Messages[0].Text != "why did it fail?" {
		t.Fatalf("requests = %v", seen)
	}
	for _, want := range []string{"build_list_builds", "answer-1"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func TestChat_InteractiveKeepsHistoryAcrossTurns(t *testing.T) {
	// Arrange
	var seen []*aiv1.ChatRequest
	f, stdout := newTestFactory(t, &mockServer{chat: replyChat(&seen)}, "first\n\nsecond\n")

	// Act
	err := execAICommand(t, f, stdout, "ai", "chat", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("requests = %d, want 2 (blank line skipped)", len(seen))
	}
	second := seen[1].Messages
	want := []struct {
		role aiv1.ChatRole
		text string
	}{
		{aiv1.ChatRole_CHAT_ROLE_USER, "first"},
		{aiv1.ChatRole_CHAT_ROLE_ASSISTANT, "answer-1"},
		{aiv1.ChatRole_CHAT_ROLE_USER, "second"},
	}
	if len(second) != len(want) {
		t.Fatalf("second history = %v", second)
	}
	for i, w := range want {
		if second[i].Role != w.role || second[i].Text != w.text {
			t.Errorf("history[%d] = %v, want %v %q", i, second[i], w.role, w.text)
		}
	}
}

func TestChat_RequiresProject(t *testing.T) {
	f, stdout := newTestFactory(t, &mockServer{}, "")

	err := execAICommand(t, f, stdout, "ai", "chat", "hello")

	if err == nil {
		t.Fatal("chat without --project succeeded")
	}
}

func TestChat_ServerErrorFailsTheCommand(t *testing.T) {
	var seen []*aiv1.ChatRequest
	f, stdout := newTestFactory(t, &mockServer{chat: func(r *aiv1.ChatRequest, _ aiv1.AiService_ChatServer) error {
		seen = append(seen, r)
		return errPermissionDenied
	}}, "")

	err := execAICommand(t, f, stdout, "ai", "chat", "--project", "p", "hi")

	if err == nil {
		t.Fatal("chat succeeded despite server error")
	}
}

var errPermissionDenied = status.Error(codes.PermissionDenied, "no ai.models.use")
