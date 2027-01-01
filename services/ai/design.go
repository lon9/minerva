package ai

import (
	"context"
	"strings"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/caller"

	"connectrpc.com/connect/v2"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

const (
	// FeatureDesignArchitecture names the feature in ai_runs, usage and audit rows.
	FeatureDesignArchitecture = "design_architecture"

	designTimeout   = 180 * time.Second
	designMaxSteps  = 16
	designMaxTokens = 400_000
	// maxRequirementsBytes caps the natural-language requirements.
	maxRequirementsBytes = 16 * 1024
)

// DesignerDeps are the Designer's collaborators.
type DesignerDeps struct {
	LLM       LLMFactory
	Connector ToolConnector
	Runs      *RunRecorder
	Usage     UsageStore
	Limits    DailyLimits
	Now       func() time.Time
	// Validator checks manifests, both inside the loop and once more on the
	// final answer.
	Validator ManifestValidator
}

// Designer runs DesignArchitecture. It does no authorization: the caller has
// already checked ai.models.use. It never applies a manifest.
type Designer struct{ deps DesignerDeps }

// NewDesigner returns a Designer.
func NewDesigner(deps DesignerDeps) *Designer { return &Designer{deps: deps} }

// WithDesigner enables DesignArchitecture. Without it the RPC is Unimplemented.
func WithDesigner(d *Designer) ConnectServerOption {
	return func(s *ConnectServer) { s.designer = d }
}

// DesignArchitecture checks ai.models.use, validates the input, resolves the project's
// credential and designs a manifest with the caller's own token.
func (s *ConnectServer) DesignArchitecture(ctx context.Context, req *aiv1.DesignArchitectureRequest) (*aiv1.AiRun, error) {
	if s.designer == nil || s.projects == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: architecture design is not configured")
	}
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionUse); err != nil {
		return nil, err
	}
	if err := validateDesignRequest(msg); err != nil {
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
	job, err := s.designer.prepare(ctx, s.logger, token, row, apiKey, msg)
	if err != nil {
		return nil, err
	}
	return s.startRun(ctx, s.designer.deps.Runs, job)
}

func validateDesignRequest(msg *aiv1.DesignArchitectureRequest) error {
	if _, err := uuid.Parse(msg.GetProjectId()); err != nil {
		return invalid("project_id must be a UUID")
	}
	if env := msg.GetEnvironmentId(); env != "" {
		if _, err := uuid.Parse(env); err != nil {
			return invalid("environment_id must be a UUID")
		}
	}
	reqs := msg.GetRequirements()
	if strings.TrimSpace(reqs) == "" {
		return invalid("requirements is required")
	}
	if len(reqs) > maxRequirementsBytes {
		return invalid("requirements must be at most %d bytes", maxRequirementsBytes)
	}
	return nil
}
