package ai

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/ai/v1/aiv1connect"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai/agent"
)

const (
	// FeatureChat names the feature in ai_runs, usage and audit rows.
	FeatureChat = "chat"

	chatTimeout   = 180 * time.Second
	chatMaxSteps  = 10
	chatMaxTokens = 100_000

	// MaxChatMessages and MaxChatMessageBytes bound the client-held history so
	// one request cannot replay an unbounded transcript into the model.
	MaxChatMessages     = 40
	MaxChatMessageBytes = 16 << 10
)

// ChatTools is the read-only allowlist for Chat. It excludes tools that return
// credentials (connection info, storage credentials) and other AI features.
var ChatTools = []string{
	"project_get_project",
	"project_list_environments",
	"project_get_environment",
	"project_list_enabled_services",
	"application_get_application",
	"application_list_applications",
	"build_get_build",
	"build_list_builds",
	"build_get_build_logs",
	"release_get_release",
	"release_list_releases",
	"workload_observability_query_workload_logs",
	"workload_observability_get_workload_metrics",
	"database_get_database",
	"database_list_databases",
	"database_list_backups",
	"database_get_usage",
	"function_get_function",
	"function_list_functions",
	"function_list_function_versions",
	"storage_get_bucket",
	"storage_list_buckets",
	"routing_get_custom_domain",
	"routing_list_custom_domains",
	"metering_get_project_usage",
	"metering_list_meters",
	"job_get_job",
	"job_list_jobs",
	"job_list_job_runs",
	"pub_sub_get_topic",
	"pub_sub_list_topics",
	"pub_sub_get_subscription",
	"pub_sub_list_subscriptions",
	"pub_sub_get_usage",
	"config_get_config_revision",
	"config_list_config_revisions",
}

const chatSystemPrompt = `You answer questions about a project on a PaaS.
Use only the provided read-only tools to look things up, and say so when you could not find out.
You cannot change anything. If the user wants a change, explain how to make it themselves.
Keep answers short and concrete.
The project's ID is %s. Pass it as the project_id argument of any tool that takes one; never guess an ID.`

// Chatter runs the read-only chat. Like Analyzer it does no authorization: the
// caller has already checked ai.models.use. It keeps no state between requests.
type Chatter struct{ deps AnalyzerDeps }

// NewChatter returns a Chatter.
func NewChatter(deps AnalyzerDeps) *Chatter { return &Chatter{deps: deps} }

// WithChatter enables Chat. Without it the RPC is Unimplemented.
func WithChatter(c *Chatter) ConnectServerOption {
	return func(s *ConnectServer) { s.chatter = c }
}

// Chat checks ai.models.use, resolves the project's credential and answers with the
// caller's own token, streaming tool progress and then the final answer.
func (s *ConnectServer) Chat(ctx context.Context, req *aiv1.ChatRequest, stream aiv1connect.AiServiceChatServerStream) error {
	if s.chatter == nil || s.projects == nil {
		return connect.NewError(connect.CodeUnimplemented, "ai: chat is not configured")
	}
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionUse); err != nil {
		return err
	}
	history, err := chatHistory(msg)
	if err != nil {
		return err
	}
	token := bearerToken(caller.RequestHeaders(ctx).Get("Authorization"))
	if token == "" {
		return connect.NewError(connect.CodeUnauthenticated, "ai: bearer token required")
	}
	row, found, err := s.resolveCredential(ctx, msg.GetProjectId())
	if err != nil {
		return err
	}
	if !found {
		return connect.NewError(connect.CodeFailedPrecondition, "ai: no AI credential is configured for this project")
	}
	apiKey, err := s.core.openKey(ctx, s.logger, row)
	if err != nil {
		return err
	}
	return s.chatter.run(ctx, s, req, stream, token, row, apiKey, history)
}

func chatHistory(msg *aiv1.ChatRequest) ([]llm.Message, error) {
	if _, err := uuid.Parse(msg.GetProjectId()); err != nil {
		return nil, invalid("project_id must be a UUID")
	}
	in := msg.GetMessages()
	if len(in) == 0 || len(in) > MaxChatMessages {
		return nil, invalid("messages must hold between 1 and %d entries", MaxChatMessages)
	}
	out := make([]llm.Message, len(in))
	for i, m := range in {
		switch m.GetRole() {
		case aiv1.ChatRole_CHAT_ROLE_USER:
			out[i].Role = llm.RoleUser
		case aiv1.ChatRole_CHAT_ROLE_ASSISTANT:
			out[i].Role = llm.RoleAssistant
		default:
			return nil, invalid("messages[%d].role must be USER or ASSISTANT", i)
		}
		if m.GetText() == "" || len(m.GetText()) > MaxChatMessageBytes {
			return nil, invalid("messages[%d].text must be 1 to %d bytes", i, MaxChatMessageBytes)
		}
		out[i].Text = m.GetText()
	}
	if out[len(out)-1].Role != llm.RoleUser {
		return nil, invalid("the last message must be from the user")
	}
	return out, nil
}

func (c *Chatter) run(
	ctx context.Context, s *ConnectServer, req *aiv1.ChatRequest,
	stream chatSender, token string, row airepo.Credential, apiKey string,
	history []llm.Message,
) error {
	ctx, cancel := context.WithTimeout(ctx, chatTimeout)
	defer cancel()
	logger, projectID := s.logger, req.GetProjectId()

	provider, err := c.deps.LLM.NewClient(row.Provider, row.BaseURL, apiKey)
	if err != nil {
		logger.ErrorContext(ctx, "ai: build llm client failed", "credential_id", row.ID, "error", sanitizeError(err.Error(), apiKey))
		return connect.NewError(connect.CodeFailedPrecondition, "ai: the credential cannot be used")
	}
	session, err := c.deps.Connector.Connect(ctx, token, ChatTools)
	if err != nil {
		logger.ErrorContext(ctx, "ai: connect tools failed", "error", sanitizeError(err.Error(), apiKey))
		return connect.NewError(connect.CodeUnavailable, "ai: tools are unavailable")
	}
	defer func() { _ = session.Close() }()
	session = scopeToolSession(session, projectID, "")

	meter := NewUsageMeter(c.deps.Usage, airepo.UsageKey{
		CredentialID: row.ID, ProjectID: projectID, Feature: FeatureChat,
	}, c.deps.Limits, c.deps.Now)
	info := RunInfo{
		ProjectID: projectID, Feature: FeatureChat, CredentialID: row.ID,
		Provider: row.Provider, Model: row.FastModel,
	}
	// A failed Send means the client left: stop the run rather than keep
	// spending tokens on an answer nobody will read.
	var sendErr error
	send := func(e *aiv1.ChatEvent) {
		if sendErr != nil {
			return
		}
		if sendErr = stream.Send(e); sendErr != nil {
			cancel()
		}
	}
	res, err := c.deps.Runs.Execute(ctx, info, func(ctx context.Context) (*agent.Result, error) {
		return agent.Run(ctx, agent.Config{
			Client: provider, Model: row.FastModel, System: fmt.Sprintf(chatSystemPrompt, projectID),
			Tools: session.Tools(), Runner: session,
			MaxSteps: chatMaxSteps, MaxTokens: chatMaxTokens,
			Mask: agent.NewMasker(allMaskCategories...), Quota: meter,
			OnEvent: func(e agent.Event) { send(chatEvent(e)) },
		}, history)
	})
	if sendErr != nil {
		return sendErr
	}
	if err != nil {
		return runError(ctx, logger, err, apiKey, "chat")
	}
	send(&aiv1.ChatEvent{Event: &aiv1.ChatEvent_Done{Done: &aiv1.ChatDone{
		Text: res.Text, InputTokens: int64(res.Usage.InputTokens), OutputTokens: int64(res.Usage.OutputTokens),
	}}})
	return sendErr
}

func chatEvent(e agent.Event) *aiv1.ChatEvent {
	switch e.Kind {
	case agent.EventText:
		return &aiv1.ChatEvent{Event: &aiv1.ChatEvent_Text{Text: e.Text}}
	case agent.EventToolCall:
		return &aiv1.ChatEvent{Event: &aiv1.ChatEvent_ToolCall{ToolCall: &aiv1.ChatToolCall{Tool: e.Tool}}}
	default:
		return &aiv1.ChatEvent{Event: &aiv1.ChatEvent_ToolResult{ToolResult: &aiv1.ChatToolResult{Tool: e.Tool, IsError: e.IsError}}}
	}
}

// chatSender is the send side of a Chat stream.
type chatSender interface {
	Send(*aiv1.ChatEvent) error
}
