package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai/agent"
)

const designSystemPrompt = `You design an architecture for a project on a PaaS and express it as a manifest.
Use the read-only tools to see what the project already has. Call describe_manifest_kinds before writing a manifest, and validate_manifest until it reports valid with no errors.
Rules:
- Write multi-document YAML with apiVersion minerva.dev/v1. Never set metadata.project. Leave metadata.environment unset unless the manifest declares that Environment.
- Never write secret values. A Config references secrets through spec.secretRefs (environment variable name, secret name, version number). Do not declare a Secret that a Config of the same manifest references: a new Secret has no value, so the apply would stop. List in "assumptions" each secret and version the user must create before applying.
- Design only what the requirements describe. Do not add a component, an image or a setting the requirements did not ask for, and do not report as missing something they did not ask for.
- Do not silently replace or drop a requirement. If a requirement needs a capability that no kind provides, list that requirement in "unsupported". "unsupported" holds nothing else: a value you chose goes in "assumptions".
- Any value you chose that the requirements did not state goes in "assumptions".
- An external image must be pinned by digest (name@sha256:...). If the requirements give only a tag, never invent a digest: leave that Application's release block out (it is created but runs nothing) and list in "unsupported" that the user must provide the digest.
- A service that is not enabled on the project is not a limit: design with it anyway, and never drop a requirement for that reason. Name each such service in "assumptions" so the user knows to enable it before applying.
The project's ID is %s.%s
When done, reply with exactly two parts, in this order. First a JSON object:
{"summary": string, "design_notes": [string], "unsupported": [string], "assumptions": [string]}
Then the manifest in one fenced block that starts with ` + "```yaml" + ` and ends with ` + "```" + `. Write the manifest as plain YAML there, never inside the JSON.`

// designManifestMasker finds secret values written into a manifest. Only the
// high-precision categories are used: the generic "secret" rule would flag a
// secretRefs entry named such as DB_PASSWORD.
var designManifestMasker = agent.NewMasker(agent.MaskPrivateKey, agent.MaskToken, agent.MaskKey)

// designJSON is the model's final answer: a JSON object for the notes and the
// manifest, which comes from a separate yaml block (a multi-line YAML document
// inside a JSON string is easy to get wrong, one bad escape loses the answer).
type designJSON struct {
	Summary      string   `json:"summary"`
	DesignNotes  []string `json:"design_notes"`
	ManifestYAML string   `json:"-"`
	Unsupported  []string `json:"unsupported"`
	Assumptions  []string `json:"assumptions"`
}

var yamlBlock = regexp.MustCompile("(?s)```(?:yaml|yml)[ \\t]*\\r?\\n(.*?)```")

// prepare builds the run of one design.
func (d *Designer) prepare(
	ctx context.Context, logger *slog.Logger, token string,
	row airepo.Credential, apiKey string, in *aiv1.DesignArchitectureRequest,
) (aiJob, error) {
	provider, err := d.deps.LLM.NewClient(row.Provider, row.BaseURL, apiKey)
	if err != nil {
		logger.ErrorContext(ctx, "ai: build llm client failed", "credential_id", row.ID, "error", sanitizeError(err.Error(), apiKey))
		return aiJob{}, connect.NewError(connect.CodeFailedPrecondition, "ai: the credential cannot be used")
	}
	projectID, envID := in.GetProjectId(), in.GetEnvironmentId()
	requirements := in.GetRequirements()
	exec := func(ctx context.Context) (*aiv1.AiRun, *agent.Result, error) {
		session, err := d.deps.Connector.Connect(ctx, token, DesignTools)
		if err != nil {
			logger.ErrorContext(ctx, "ai: connect tools failed", "error", sanitizeError(err.Error(), apiKey))
			return nil, nil, connect.NewError(connect.CodeUnavailable, "ai: tools are unavailable")
		}
		defer func() { _ = session.Close() }()

		box := newDesignToolbox(scopeToolSession(session, projectID, envID), d.deps.Validator, token, projectID, envID)
		cfg := designAgentConfig(provider, row.SmartModel, projectID, envID, box)
		cfg.Quota = NewUsageMeter(d.deps.Usage, airepo.UsageKey{
			CredentialID: row.ID, ProjectID: projectID, Feature: FeatureDesignArchitecture,
		}, d.deps.Limits, d.deps.Now)
		res, err := agent.Run(ctx, cfg, []llm.Message{{Role: llm.RoleUser, Text: requirements}})
		if err != nil {
			return nil, res, err
		}
		out, err := d.finalize(ctx, logger, token, projectID, envID, res.Text)
		if err != nil {
			return nil, res, err
		}
		return &aiv1.AiRun{Result: &aiv1.AiRun_Design{Design: out}}, res, nil
	}
	return aiJob{
		info: RunInfo{
			ProjectID: projectID, Feature: FeatureDesignArchitecture, CredentialID: row.ID,
			Provider: row.Provider, Model: row.SmartModel,
		},
		timeout: designTimeout, what: "design", apiKey: apiKey, exec: exec,
	}, nil
}

// designAgentConfig is the loop configuration for one design run. The quota is
// left to the caller. The design evaluation uses it too, so it measures the
// loop that production runs.
func designAgentConfig(client llm.Client, model, projectID, envID string, box *designToolbox) agent.Config {
	scope := ""
	if envID != "" {
		scope = fmt.Sprintf(" Design for the Environment whose ID is %s; it already exists.", envID)
	}
	return agent.Config{
		Client: client, Model: model, System: fmt.Sprintf(designSystemPrompt, projectID, scope),
		Tools: box.Tools(), Runner: box,
		MaxSteps: designMaxSteps, MaxTokens: designMaxTokens,
		Mask: agent.NewMasker(allMaskCategories...),
	}
}

// finalize builds the response from the model's answer, then re-validates the
// manifest itself: valid, plan and errors come from the check, never from what
// the model claims.
func (d *Designer) finalize(ctx context.Context, logger *slog.Logger, token, projectID, envID, text string) (*aiv1.DesignArchitectureResult, error) {
	ans, ok := parseDesign(text)
	out := &aiv1.DesignArchitectureResult{
		Summary: ans.Summary, DesignNotes: ans.DesignNotes, ManifestYaml: ans.ManifestYAML,
		Unsupported: ans.Unsupported, Assumptions: ans.Assumptions,
	}
	if !ok {
		out.Errors = []string{"the model did not return a manifest"}
		return out, nil
	}
	res, err := d.deps.Validator.Check(ctx, token, projectID, envID, ans.ManifestYAML)
	if err != nil {
		logger.WarnContext(ctx, "ai: final manifest check failed", "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "ai: the manifest could not be validated")
	}
	res = rejectPlaceholderDigest(res, ans.ManifestYAML)
	out.Valid, out.Errors = res.Valid, res.Errors
	if redacted, found := designManifestMasker.Mask(ans.ManifestYAML); len(found) > 0 {
		out.ManifestYaml = redacted
		out.Valid = false
		out.Errors = append(out.Errors, "the manifest contains what looks like a secret value; reference it with secretRefs instead")
	}
	if out.Valid {
		out.Plan = res.Plan
	}
	return out, nil
}

// parseDesign reads the model's answer: the manifest from its yaml block and
// the notes from the JSON object, tolerating prose and a json fence around it.
// A manifest with unreadable notes is still a manifest. ok is false when no
// manifest could be read; the text is then the summary.
func parseDesign(text string) (designJSON, bool) {
	var a designJSON
	m := yamlBlock.FindStringSubmatchIndex(text)
	if m != nil {
		a.ManifestYAML = strings.TrimSpace(text[m[2]:m[3]])
	}
	if a.ManifestYAML != "" {
		rest := text[:m[0]] + text[m[1]:]
		if start, end := strings.Index(rest, "{"), strings.LastIndex(rest, "}"); start >= 0 && end > start {
			notes := a
			if json.Unmarshal([]byte(rest[start:end+1]), &notes) == nil {
				a = notes
				a.ManifestYAML = strings.TrimSpace(text[m[2]:m[3]])
			}
		}
		return a, true
	}
	text = strings.TrimSpace(text)
	if len(text) > maxFallbackSummaryBytes {
		text = text[:maxFallbackSummaryBytes]
	}
	return designJSON{Summary: text}, false
}
