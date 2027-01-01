package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/caller"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai/agent"
)

const (
	// FeatureAnalyzeFailure names the feature in ai_runs, usage and audit rows.
	FeatureAnalyzeFailure = "analyze_failure"

	analyzeTimeout   = 120 * time.Second
	analyzeMaxSteps  = 12
	analyzeMaxTokens = 150_000
	// maxFallbackSummaryBytes caps the free text returned when the model did not
	// produce the requested JSON.
	maxFallbackSummaryBytes = 2000
)

// AnalyzeFailureTools is the read-only allowlist for AnalyzeFailure. The loop
// never runs a tool outside it, whatever the model asks for.
var AnalyzeFailureTools = []string{
	"build_get_build",
	"build_get_build_logs",
	"release_get_release",
	"release_list_releases",
	"application_get_application",
	"workload_observability_query_workload_logs",
	"workload_observability_get_workload_metrics",
}

// ToolSession is a connected, allowlisted set of tools for one run.
type ToolSession interface {
	agent.ToolRunner
	Tools() []llm.ToolDefinition
	Close() error
}

// ToolConnector opens a ToolSession that calls tools with the caller's token.
type ToolConnector interface {
	Connect(ctx context.Context, token string, allow []string) (ToolSession, error)
}

// LLMFactory builds a provider client from a stored credential.
type LLMFactory interface {
	NewClient(provider, baseURL, apiKey string) (llm.Client, error)
}

// AnalyzerDeps are the Analyzer's collaborators.
type AnalyzerDeps struct {
	LLM       LLMFactory
	Connector ToolConnector
	Runs      *RunRecorder
	Usage     UsageStore
	Limits    DailyLimits
	Now       func() time.Time
}

// Analyzer runs the deploy-failure analysis. It does no authorization: the
// caller has already checked ai.models.use.
type Analyzer struct{ deps AnalyzerDeps }

// NewAnalyzer returns an Analyzer.
func NewAnalyzer(deps AnalyzerDeps) *Analyzer { return &Analyzer{deps: deps} }

// WithAnalyzer enables AnalyzeFailure. Without it the RPC is Unimplemented.
func WithAnalyzer(a *Analyzer) ConnectServerOption {
	return func(s *ConnectServer) { s.analyzer = a }
}

const analyzeSystemPrompt = `You diagnose why a deployment on a PaaS failed.
Use only the provided read-only tools to inspect the target, its Build and Release state, and its logs.
Do not guess at facts you have not seen. When done, reply with ONLY a JSON object:
{"summary": string, "probable_cause": string, "evidence": [{"source": tool name, "excerpt": exact text you saw}], "suggestions": [string]}
Every evidence excerpt must be copied verbatim from a tool result. Put inference in probable_cause, not in evidence.`

var allMaskCategories = []agent.MaskCategory{
	agent.MaskPrivateKey, agent.MaskToken, agent.MaskKey, agent.MaskSecret, agent.MaskEmail,
}

// AnalyzeFailure checks ai.models.use, resolves the project's credential and runs the
// analysis with the caller's own token.
func (s *ConnectServer) AnalyzeFailure(ctx context.Context, req *aiv1.AnalyzeFailureRequest) (*aiv1.AiRun, error) {
	if s.analyzer == nil || s.projects == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: analysis is not configured")
	}
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionUse); err != nil {
		return nil, err
	}
	prompt, err := describeTarget(msg)
	if err != nil {
		return nil, err
	}
	token := bearerToken(caller.RequestHeaders(ctx).Get("Authorization"))
	if token == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "ai: bearer token required")
	}
	row, found, err := s.resolveCredential(ctx, msg.GetProjectId())
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "ai: no AI credential is configured for this project")
	}
	apiKey, err := s.core.openKey(ctx, s.logger, row)
	if err != nil {
		return nil, err
	}
	job, err := s.analyzer.prepare(ctx, s.logger, token, row, apiKey, msg.GetProjectId(), msg.GetEnvironmentId(), prompt)
	if err != nil {
		return nil, err
	}
	return s.startRun(ctx, s.analyzer.deps.Runs, job)
}

var resourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

func describeTarget(msg *aiv1.AnalyzeFailureRequest) (string, error) {
	if _, err := uuid.Parse(msg.GetProjectId()); err != nil {
		return "", invalid("project_id must be a UUID")
	}
	if _, err := uuid.Parse(msg.GetEnvironmentId()); err != nil {
		return "", invalid("environment_id must be a UUID")
	}
	var kind, id string
	switch t := msg.GetTarget().(type) {
	case *aiv1.AnalyzeFailureRequest_BuildId:
		kind, id = "Build", t.BuildId
	case *aiv1.AnalyzeFailureRequest_ReleaseId:
		kind, id = "Release", t.ReleaseId
	case *aiv1.AnalyzeFailureRequest_ApplicationId:
		kind, id = "Application", t.ApplicationId
	default:
		return "", invalid("exactly one of build_id, release_id or application_id is required")
	}
	if !resourceIDPattern.MatchString(id) {
		return "", invalid("%s id must be 1-63 letters, digits, '-' or '_'", strings.ToLower(kind))
	}
	return fmt.Sprintf("Analyze why this %s failed. project_id=%s environment_id=%s %s_id=%s",
		kind, msg.GetProjectId(), msg.GetEnvironmentId(), strings.ToLower(kind), id), nil
}

func bearerToken(h string) string {
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

// prepare builds the run of one analysis.
func (a *Analyzer) prepare(
	ctx context.Context, logger *slog.Logger, token string,
	row airepo.Credential, apiKey, projectID, environmentID, prompt string,
) (aiJob, error) {
	provider, err := a.deps.LLM.NewClient(row.Provider, row.BaseURL, apiKey)
	if err != nil {
		logger.ErrorContext(ctx, "ai: build llm client failed", "credential_id", row.ID, "error", sanitizeError(err.Error(), apiKey))
		return aiJob{}, connect.NewError(connect.CodeFailedPrecondition, "ai: the credential cannot be used")
	}
	exec := func(ctx context.Context) (*aiv1.AiRun, *agent.Result, error) {
		session, err := a.deps.Connector.Connect(ctx, token, AnalyzeFailureTools)
		if err != nil {
			logger.ErrorContext(ctx, "ai: connect tools failed", "error", sanitizeError(err.Error(), apiKey))
			return nil, nil, connect.NewError(connect.CodeUnavailable, "ai: tools are unavailable")
		}
		defer func() { _ = session.Close() }()
		session = scopeToolSession(session, projectID, environmentID)

		meter := NewUsageMeter(a.deps.Usage, airepo.UsageKey{
			CredentialID: row.ID, ProjectID: projectID, Feature: FeatureAnalyzeFailure,
		}, a.deps.Limits, a.deps.Now)
		recorder := &resultRecorder{inner: session}
		res, err := agent.Run(ctx, agent.Config{
			Client: provider, Model: row.SmartModel, System: analyzeSystemPrompt,
			Tools: session.Tools(), Runner: recorder,
			MaxSteps: analyzeMaxSteps, MaxTokens: analyzeMaxTokens,
			Mask: agent.NewMasker(allMaskCategories...), Quota: meter,
		}, []llm.Message{{Role: llm.RoleUser, Text: prompt}})
		if err != nil {
			return nil, res, err
		}
		out := parseAnalysis(res.Text)
		out.Evidence = groundEvidence(out.Evidence, recorder.outputs())
		return &aiv1.AiRun{Result: &aiv1.AiRun_Analysis{Analysis: out}}, res, nil
	}
	return aiJob{
		info: RunInfo{
			ProjectID: projectID, Feature: FeatureAnalyzeFailure, CredentialID: row.ID,
			Provider: row.Provider, Model: row.SmartModel,
		},
		timeout: analyzeTimeout, what: "analysis", apiKey: apiKey, exec: exec,
	}, nil
}

type resultRecorder struct {
	inner agent.ToolRunner
	mu    sync.Mutex
	seen  []string
}

func (r *resultRecorder) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	out, err := r.inner.Run(ctx, name, args)
	if out != "" {
		r.mu.Lock()
		r.seen = append(r.seen, out)
		r.mu.Unlock()
	}
	return out, err
}

func (r *resultRecorder) outputs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}

// groundEvidence keeps only excerpts that appear in a tool result, ignoring
// whitespace differences. The model sees masked text, so an excerpt may match
// either the raw or the masked form. Anything else is invented and is dropped.
func groundEvidence(in []*aiv1.AnalyzeFailureEvidence, outputs []string) []*aiv1.AnalyzeFailureEvidence {
	masker := agent.NewMasker(allMaskCategories...)
	haystacks := make([]string, 0, len(outputs)*2)
	for _, o := range outputs {
		masked, _ := masker.Mask(o)
		haystacks = append(haystacks, normalizeSpace(o), normalizeSpace(masked))
	}
	var kept []*aiv1.AnalyzeFailureEvidence
	for _, e := range in {
		want := normalizeSpace(e.GetExcerpt())
		if want == "" {
			continue
		}
		for _, h := range haystacks {
			if strings.Contains(h, want) {
				kept = append(kept, e)
				break
			}
		}
	}
	return kept
}

func normalizeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// runError maps a run failure to a client-safe error. Raw text from the
// provider or tools is logged (key redacted) but never returned.
func runError(ctx context.Context, logger *slog.Logger, err error, apiKey, what string) error {
	logger.WarnContext(ctx, "ai: run failed", "feature", what, "error", sanitizeError(err.Error(), apiKey))
	var lerr *llm.Error
	switch {
	case errors.Is(err, agent.ErrLimitExceeded), errors.Is(err, agent.ErrDailyLimitExceeded):
		return connect.NewError(connect.CodeResourceExhausted, "ai: usage limit reached")
	case errors.Is(err, context.DeadlineExceeded):
		return connect.Errorf(connect.CodeDeadlineExceeded, "ai: %s timed out", what)
	case errors.Is(err, context.Canceled):
		return connect.Errorf(connect.CodeCanceled, "ai: %s canceled", what)
	case errors.As(err, &lerr) && lerr.Kind == llm.KindAuth:
		return connect.NewError(connect.CodeFailedPrecondition, "ai: the provider rejected the credential")
	case errors.As(err, &lerr) && lerr.Kind == llm.KindRateLimit:
		return connect.NewError(connect.CodeResourceExhausted, "ai: the provider rate limit was reached")
	}
	return connect.Errorf(connect.CodeUnavailable, "ai: %s failed", what)
}

type analysisJSON struct {
	Summary       string `json:"summary"`
	ProbableCause string `json:"probable_cause"`
	Evidence      []struct {
		Source  string `json:"source"`
		Excerpt string `json:"excerpt"`
	} `json:"evidence"`
	Suggestions []string `json:"suggestions"`
}

// parseAnalysis reads the model's JSON answer, tolerating a code fence or
// surrounding prose. If no JSON object parses, the text becomes the summary so
// the user still gets the model's findings.
func parseAnalysis(text string) *aiv1.AnalyzeFailureResult {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start >= 0 && end > start {
		var a analysisJSON
		if json.Unmarshal([]byte(text[start:end+1]), &a) == nil && a.Summary != "" {
			out := &aiv1.AnalyzeFailureResult{
				Summary: a.Summary, ProbableCause: a.ProbableCause, Suggestions: a.Suggestions,
			}
			for _, e := range a.Evidence {
				out.Evidence = append(out.Evidence, &aiv1.AnalyzeFailureEvidence{Source: e.Source, Excerpt: e.Excerpt})
			}
			return out
		}
	}
	text = strings.TrimSpace(text)
	if len(text) > maxFallbackSummaryBytes {
		text = text[:maxFallbackSummaryBytes]
	}
	return &aiv1.AnalyzeFailureResult{Summary: text}
}
