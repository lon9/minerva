package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/lon9/minerva/pkg/llm"
	"github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/ai/agent"
)

// Local tool names the design loop adds to the read-only MCP tools.
const (
	ToolDescribeManifestKinds = "describe_manifest_kinds"
	ToolValidateManifest      = "validate_manifest"
)

// DesignTools is the read-only MCP allowlist for DesignArchitecture: the same
// reads as Chat, none of which return credentials.
var DesignTools = ChatTools

// ManifestValidator checks a manifest for one project with the caller's token.
type ManifestValidator interface {
	Check(ctx context.Context, token, projectID, environmentID, manifestYAML string) (CheckResult, error)
}

// designToolbox adds the two local tools to an MCP session. validate_manifest
// is bound to one project and environment at construction: the model cannot
// choose another scope, and nothing here can apply a manifest.
type designToolbox struct {
	inner         agent.ToolRunner
	tools         []llm.ToolDefinition
	validator     ManifestValidator
	token         string
	projectID     string
	environmentID string
}

func newDesignToolbox(session ToolSession, v ManifestValidator, token, projectID, environmentID string) *designToolbox {
	local := []llm.ToolDefinition{
		{
			Name:        ToolDescribeManifestKinds,
			Description: "Describe every manifest kind: its scope, name rule, writable spec fields, references and reserved fields. Call this before writing a manifest.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		{
			Name:        ToolValidateManifest,
			Description: "Validate a manifest (multi-document YAML) against this project and return whether it is valid, the errors, and what applying it would do. Fix every error and call again.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"manifest_yaml":{"type":"string"}},"required":["manifest_yaml"]}`),
		},
	}
	return &designToolbox{
		inner: session, tools: append(append([]llm.ToolDefinition(nil), session.Tools()...), local...),
		validator: v, token: token, projectID: projectID, environmentID: environmentID,
	}
}

// DesignKinds describes the manifest kinds a design may declare: all but those
// that grant access (ADR-0180).
func DesignKinds() []manifest.KindDoc {
	return slices.DeleteFunc(manifest.DescribeKinds(), func(d manifest.KindDoc) bool { return d.Kind.GrantsAccess() })
}

func (b *designToolbox) Tools() []llm.ToolDefinition { return b.tools }

func (b *designToolbox) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	switch name {
	case ToolDescribeManifestKinds:
		out, err := json.Marshal(DesignKinds())
		return string(out), err
	case ToolValidateManifest:
		var in struct {
			ManifestYAML string `json:"manifest_yaml"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", fmt.Errorf("validate_manifest: arguments must be {\"manifest_yaml\": string}: %w", err)
		}
		res, err := b.validator.Check(ctx, b.token, b.projectID, b.environmentID, in.ManifestYAML)
		if err != nil {
			return "", errors.New("validate_manifest: the check could not run; try again")
		}
		out, err := json.Marshal(checkJSON(rejectPlaceholderDigest(res, in.ManifestYAML)))
		return string(out), err
	}
	return b.inner.Run(ctx, name, args)
}

func checkJSON(r CheckResult) map[string]any {
	plan := make([]map[string]string, 0, len(r.Plan))
	for _, e := range r.Plan {
		plan = append(plan, map[string]string{"kind": e.GetKind(), "name": e.GetName(), "action": e.GetAction()})
	}
	return map[string]any{"valid": r.Valid, "errors": r.Errors, "plan": plan}
}
