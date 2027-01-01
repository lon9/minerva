package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/proto/paas/ai/v1/aiv1connect"
	"github.com/lon9/minerva/services/ai"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// newChatFixture is the analyze fixture with Chat enabled. Chat is a server
// stream, so it is driven over HTTP with a real Connect client.
func newChatFixture(t *testing.T, allow []string) (*analyzeFixture, aiv1connect.AiServiceClient) {
	t.Helper()
	a := newAnalyzeFixture(t, allow)
	deps := ai.AnalyzerDeps{
		LLM: a.factory, Connector: a.connector,
		Runs: ai.NewRunRecorder(a.runs, auditlog.Discard, nil), Usage: a.usage,
	}
	core := ai.NewCredentialCore(a.store, a.keyring, testPolicy(), a.verify)
	a.srv = ai.NewConnectServer(core, a.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithProjectOrganizations(a.projects), ai.WithChatter(ai.NewChatter(deps)))
	mux := http.NewServeMux()
	server := connect.NewServer()
	aiv1connect.RegisterAiServiceHandler(server, a.srv)
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(0))
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)
	return a, aiv1connect.NewAiServiceClient(connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL, connecthttp.WithReadMaxBytes(0))))
}

func chatReq(msg *aiv1.ChatRequest, token string) *aiv1.ChatRequest {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "u1")
	if token != "" {
		connecttest.Header(req).Set("Authorization", "Bearer "+token)
	}
	return req
}

func (a *analyzeFixture) question(text string) *aiv1.ChatRequest {
	return &aiv1.ChatRequest{ProjectId: a.project, Messages: []*aiv1.ChatMessage{
		{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: text},
	}}
}

// drain reads the stream to its end and returns the events and the final error.
func drain(t *testing.T, c aiv1connect.AiServiceClient, req *aiv1.ChatRequest) ([]*aiv1.ChatEvent, error) {
	t.Helper()
	stream, err := c.Chat(connecttest.ClientRequest(context.Background(), req))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var events []*aiv1.ChatEvent
	var streamErr error
	for {
		msg, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
		events = append(events, msg)
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}
	return events, streamErr
}

func TestChat_DeniedWithoutUsePermission(t *testing.T) {
	a, c := newChatFixture(t, nil)
	a.seedCredential(t)

	_, err := drain(t, c, chatReq(a.question("hi"), "tok"))

	requireCode(t, err, connect.CodePermissionDenied)
	a.requireNothingRan(t)
}

func TestChat_DeniedWhenPermissionCheckFails(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.checker.err = errors.New("iam down")

	_, err := drain(t, c, chatReq(a.question("hi"), "tok"))

	require.Error(t, err)
	a.requireNothingRan(t)
}

func TestChat_NoCredentialIsFailedPrecondition(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})

	_, err := drain(t, c, chatReq(a.question("hi"), "tok"))

	requireCode(t, err, connect.CodeFailedPrecondition)
	a.requireNothingRan(t)
}

func TestChat_RequiresBearerToken(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)

	_, err := drain(t, c, chatReq(a.question("hi"), ""))

	requireCode(t, err, connect.CodeUnauthenticated)
	a.requireNothingRan(t)
}

func TestChat_RejectsBadInput(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	user := &aiv1.ChatMessage{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: "hi"}
	assistant := &aiv1.ChatMessage{Role: aiv1.ChatRole_CHAT_ROLE_ASSISTANT, Text: "hello"}
	many := make([]*aiv1.ChatMessage, ai.MaxChatMessages+1)
	for i := range many {
		many[i] = user
	}
	cases := map[string]*aiv1.ChatRequest{
		"bad project":       {ProjectId: "nope", Messages: []*aiv1.ChatMessage{user}},
		"no messages":       {ProjectId: a.project},
		"ends with model":   {ProjectId: a.project, Messages: []*aiv1.ChatMessage{user, assistant}},
		"unspecified role":  {ProjectId: a.project, Messages: []*aiv1.ChatMessage{{Text: "hi"}}},
		"empty text":        {ProjectId: a.project, Messages: []*aiv1.ChatMessage{{Role: aiv1.ChatRole_CHAT_ROLE_USER}}},
		"too many messages": {ProjectId: a.project, Messages: many},
		"oversized message": {ProjectId: a.project, Messages: []*aiv1.ChatMessage{
			{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: strings.Repeat("a", ai.MaxChatMessageBytes+1)}}},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := drain(t, c, chatReq(msg, "tok"))
			requireCode(t, err, connect.CodeInvalidArgument)
			a.requireNothingRan(t)
		})
	}
}

func TestChat_StreamsProgressThenAnswer(t *testing.T) {
	// Arrange
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "build_get_build", Arguments: json.RawMessage(`{}`)}},
			Usage: llm.Usage{InputTokens: 100, OutputTokens: 10}},
		{Text: "The latest build succeeded.", Usage: llm.Usage{InputTokens: 200, OutputTokens: 20}},
	}
	msg := a.question("how did the last build go?")
	msg.Messages = append([]*aiv1.ChatMessage{
		{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: "hello"},
		{Role: aiv1.ChatRole_CHAT_ROLE_ASSISTANT, Text: "hi, ask me about this project"},
	}, msg.Messages...)

	// Act
	events, err := drain(t, c, chatReq(msg, "user-token"))

	// Assert
	require.NoError(t, err)
	require.Len(t, events, 3)
	require.Equal(t, "build_get_build", events[0].GetToolCall().GetTool())
	require.Equal(t, "build_get_build", events[1].GetToolResult().GetTool())
	require.False(t, events[1].GetToolResult().GetIsError())
	done := events[2].GetDone()
	require.Equal(t, "The latest build succeeded.", done.GetText())
	require.EqualValues(t, 300, done.GetInputTokens())
	require.EqualValues(t, 30, done.GetOutputTokens())

	require.Equal(t, "user-token", a.connector.token, "the caller's token is forwarded")
	require.Equal(t, ai.ChatTools, a.connector.allow)
	require.Equal(t, "fast-m", a.llm.requests[0].Model)
	require.Len(t, a.llm.requests[0].Messages, 3, "the client-held history is replayed")
	require.True(t, a.connector.session.closed)
	require.Len(t, a.runs.started, 1)
	require.Equal(t, "chat", a.runs.started[0].Feature)
}

func TestChat_SystemPromptNamesTheProjectForToolArguments(t *testing.T) {
	// Arrange: without the ID the model invents one ("current-project") for the
	// tools' project_id argument and every tool call is denied.
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: "ok"}}

	// Act
	_, err := drain(t, c, chatReq(a.question("hi"), "user-token"))

	// Assert
	require.NoError(t, err)
	require.Contains(t, a.llm.requests[0].System, a.project)
}

func TestChat_AllowlistIsReadOnlyAndExcludesSecrets(t *testing.T) {
	for _, name := range ai.ChatTools {
		require.NotRegexp(t, `_(create|update|delete|set|suspend|resume|rotate|grant|revoke|start|stop)_`, name)
		require.NotContains(t, name, "credentials")
		require.NotContains(t, name, "connection_info")
	}
	require.NotContains(t, ai.ChatTools, "ai_analyze_failure", "no recursion into another AI feature")
}

func TestChat_AllowlistCoversJobsPubSubAndConfigReads(t *testing.T) {
	// Arrange
	want := []string{
		"job_get_job", "job_list_jobs", "job_list_job_runs",
		"pub_sub_get_topic", "pub_sub_list_topics",
		"pub_sub_get_subscription", "pub_sub_list_subscriptions", "pub_sub_get_usage",
		"config_get_config_revision", "config_list_config_revisions",
	}

	// Assert
	for _, name := range want {
		require.Contains(t, ai.ChatTools, name)
	}
	require.NotContains(t, ai.ChatTools, "database_get_connection_info")
	require.NotContains(t, ai.ChatTools, "storage_get_storage_credentials")
}

func TestChat_BudgetExhaustionIsResourceExhausted(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	for range 50 {
		a.llm.responses = append(a.llm.responses, &llm.Response{
			ToolCalls: []llm.ToolCall{{ID: "c", Name: "build_get_build", Arguments: json.RawMessage(`{}`)}},
		})
	}

	_, err := drain(t, c, chatReq(a.question("loop"), "tok"))

	requireCode(t, err, connect.CodeResourceExhausted)
}

func TestChat_ToolConnectFailureIsUnavailableAndLeaksNothing(t *testing.T) {
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.connector.err = errors.New("dial " + testAPIKey)

	_, err := drain(t, c, chatReq(a.question("hi"), "tok"))

	requireCode(t, err, connect.CodeUnavailable)
	require.NotContains(t, err.Error(), testAPIKey)
	require.Empty(t, a.runs.started)
}

func TestChat_UnconfiguredIsUnimplemented(t *testing.T) {
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})
	mux := http.NewServeMux()
	server := connect.NewServer()
	aiv1connect.RegisterAiServiceHandler(server, a.srv)
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(0))
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)
	c := aiv1connect.NewAiServiceClient(connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL, connecthttp.WithReadMaxBytes(0))))

	_, err := drain(t, c, chatReq(a.question("hi"), "tok"))

	requireCode(t, err, connect.CodeUnimplemented)
}

func TestChat_ToolCallForAnotherProjectDoesNotReachTheTool(t *testing.T) {
	// Arrange
	a, c := newChatFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "build_get_build",
			Arguments: json.RawMessage(`{"project_id":"99999999-9999-9999-9999-999999999999"}`)}},
			Usage: llm.Usage{InputTokens: 100, OutputTokens: 10}},
		{Text: "done", Usage: llm.Usage{InputTokens: 10, OutputTokens: 1}},
	}

	// Act
	events, err := drain(t, c, chatReq(a.question("show another project"), "user-token"))

	// Assert
	require.NoError(t, err)
	require.True(t, events[1].GetToolResult().GetIsError())
	require.Empty(t, a.connector.session.called, "the foreign project_id must not reach the MCP adapter")
}
