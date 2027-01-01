package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

// fakeValidator returns a canned check result and records what it was asked.
type fakeValidator struct {
	result  ai.CheckResult
	calls   int
	token   string
	project string
	env     string
}

func (v *fakeValidator) Check(_ context.Context, token, project, env, _ string) (ai.CheckResult, error) {
	v.calls++
	v.token, v.project, v.env = token, project, env
	return v.result, nil
}

var designValidator = &fakeValidator{}

func newDesignFixture(t *testing.T, allow []string) *analyzeFixture {
	t.Helper()
	designValidator = &fakeValidator{}
	a := newAnalyzeFixture(t, allow)
	designer := ai.NewDesigner(ai.DesignerDeps{
		LLM: a.factory, Connector: a.connector,
		Runs:  ai.NewRunRecorder(a.runs, auditlog.Discard, nil),
		Usage: a.usage, Validator: designValidator,
	})
	core := ai.NewCredentialCore(a.store, a.keyring, testPolicy(), a.verify)
	a.srv = ai.NewConnectServer(core, a.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithProjectOrganizations(a.projects), ai.WithDesigner(designer), ai.WithRuns(a.results, a.runs))
	return a
}

func (a *analyzeFixture) design(t testing.TB, msg *aiv1.DesignArchitectureRequest, token string) (*aiv1.DesignArchitectureResult, error) {
	req := userReq(msg, "u1", false)
	if token != "" {
		connecttest.Header(req).Set("Authorization", "Bearer "+token)
	}
	resp, err := a.srv.DesignArchitecture(connecttest.WithRequest(t, context.Background(), req))
	if err != nil {
		return nil, err
	}
	run, err := a.finished(t, resp)
	if err != nil {
		return nil, err
	}
	return run.GetDesign(), nil
}

func (a *analyzeFixture) designRequest() *aiv1.DesignArchitectureRequest {
	return &aiv1.DesignArchitectureRequest{
		ProjectId: a.project, Requirements: "a web app with a Postgres database",
	}
}

func TestDesignArchitecture_DeniedWithoutUsePermission(t *testing.T) {
	a := newDesignFixture(t, nil)
	a.seedCredential(t)

	_, err := a.design(t, a.designRequest(), "tok")

	requireCode(t, err, connect.CodePermissionDenied)
	a.requireNothingRan(t)
}

func TestDesignArchitecture_DeniedWhenPermissionCheckFails(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.checker.err = errors.New("iam down")

	_, err := a.design(t, a.designRequest(), "tok")

	require.Error(t, err)
	a.requireNothingRan(t)
}

func TestDesignArchitecture_ChecksUseOnTheRequestedProject(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.checker.calls = nil

	_, _ = a.design(t, a.designRequest(), "tok")

	require.NotEmpty(t, a.checker.calls)
	last := a.checker.calls[len(a.checker.calls)-1]
	require.Equal(t, ai.PermissionUse, last.GetPermissionKey())
	require.Equal(t, a.project, last.GetProjectId())
}

func TestDesignArchitecture_RequiresBearerToken(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)

	_, err := a.design(t, a.designRequest(), "")

	requireCode(t, err, connect.CodeUnauthenticated)
	a.requireNothingRan(t)
}

func TestDesignArchitecture_NoCredentialIsFailedPrecondition(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})

	_, err := a.design(t, a.designRequest(), "tok")

	requireCode(t, err, connect.CodeFailedPrecondition)
	a.requireNothingRan(t)
}

func TestDesignArchitecture_RejectsBadInput(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	cases := map[string]*aiv1.DesignArchitectureRequest{
		"project_id not a uuid":     {ProjectId: "x", Requirements: "r"},
		"environment_id not a uuid": {ProjectId: a.project, EnvironmentId: "env", Requirements: "r"},
		"empty requirements":        {ProjectId: a.project, Requirements: "  "},
		"requirements over 16KiB":   {ProjectId: a.project, EnvironmentId: uuid.New().String(), Requirements: strings.Repeat("a", 16*1024+1)},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := a.design(t, msg, "tok")
			requireCode(t, err, connect.CodeInvalidArgument)
			a.requireNothingRan(t)
		})
	}
}

func TestDesignArchitecture_UnconfiguredIsUnimplemented(t *testing.T) {
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})

	_, err := a.design(t, a.designRequest(), "tok")

	requireCode(t, err, connect.CodeUnimplemented)
}

const designAnswer = `{"summary":"A bucket.","design_notes":["n"],"unsupported":["GPU nodes"],"assumptions":["region defaults"]}
` + "```yaml\nkind: Bucket\n```"

// designReply builds a final answer the way the model is told to: notes as
// JSON, the manifest in a yaml block.
func designReply(manifestYAML string) string {
	return `{"summary":"s"}` + "\n```yaml\n" + manifestYAML + "\n```"
}

func TestDesignArchitecture_ResultComesFromTheFinalCheckNotTheModel(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Errors: []string{"document 1: unknown kind"}}
	a.llm.responses = []*llm.Response{{Text: "The manifest is valid. " + designAnswer}}

	resp, err := a.design(t, a.designRequest(), "user-token")

	require.NoError(t, err)
	require.False(t, resp.GetValid(), "the model's claim is not trusted")
	require.Equal(t, []string{"document 1: unknown kind"}, resp.GetErrors())
	require.Empty(t, resp.GetPlan())
	require.Equal(t, []string{"GPU nodes"}, resp.GetUnsupported())
	require.Equal(t, []string{"region defaults"}, resp.GetAssumptions())
	require.Equal(t, "user-token", designValidator.token)
	require.Equal(t, a.project, designValidator.project)
}

func TestDesignArchitecture_ValidManifestReturnsThePlanFromTheCheck(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Valid: true, Plan: []*aiv1.DesignPlanEntry{{Kind: "Bucket", Name: "assets", Action: "create"}}}
	a.llm.responses = []*llm.Response{{Text: "```json\n" + strings.SplitN(designAnswer, "\n", 2)[0] + "\n```\n" + strings.SplitN(designAnswer, "\n", 2)[1]}}

	resp, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.True(t, resp.GetValid())
	require.Len(t, resp.GetPlan(), 1)
	require.Equal(t, "kind: Bucket", resp.GetManifestYaml())
}

func TestDesignArchitecture_NoManifestIsInvalidAndNotChecked(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: "I could not do that."}}

	resp, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.False(t, resp.GetValid())
	require.NotEmpty(t, resp.GetErrors())
	require.Zero(t, designValidator.calls)
}

func TestDesignArchitecture_OffersLocalToolsAndOnlyTheReadAllowlist(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: designAnswer}}

	_, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.Equal(t, ai.DesignTools, a.connector.allow)
	var names []string
	for _, tl := range a.llm.requests[0].Tools {
		names = append(names, tl.Name)
	}
	require.Contains(t, names, ai.ToolDescribeManifestKinds)
	require.Contains(t, names, ai.ToolValidateManifest)
}

func TestDesignArchitecture_ModelCanDescribeKindsAndValidateInTheLoop(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Errors: []string{"bad"}}
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: ai.ToolDescribeManifestKinds, Arguments: json.RawMessage(`{}`)}}},
		{ToolCalls: []llm.ToolCall{{ID: "2", Name: ai.ToolValidateManifest, Arguments: json.RawMessage(`{"manifest_yaml":"kind: Bucket"}`)}}},
		{Text: designAnswer},
	}

	_, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.Equal(t, 2, designValidator.calls, "once in the loop and once on the final answer")
	require.Empty(t, a.connector.session.called, "local tools never reach the MCP session")
	lastReq := a.llm.requests[2]
	var sawKinds bool
	for _, m := range lastReq.Messages {
		if m.Role == llm.RoleTool && strings.Contains(m.Text, "Application") {
			sawKinds = true
		}
	}
	require.True(t, sawKinds, "describe_manifest_kinds result reaches the model")
}

func TestDesignArchitecture_ValidateToolRejectsAPlaceholderDigestSoTheModelCanFixIt(t *testing.T) {
	// Arrange
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Valid: true}
	manifestYAML := "kind: Application\nrelease:\n  image: registry.example.com/shop/web@sha256:" + strings.Repeat("0", 64)
	args, err := json.Marshal(map[string]string{"manifest_yaml": manifestYAML})
	require.NoError(t, err)
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: ai.ToolValidateManifest, Arguments: args}}},
		{Text: designAnswer},
	}

	// Act
	_, err = a.design(t, a.designRequest(), "tok")

	// Assert
	require.NoError(t, err)
	var toolText string
	for _, m := range a.llm.requests[1].Messages {
		if m.Role == llm.RoleTool {
			toolText = m.Text
		}
	}
	require.Contains(t, toolText, `"valid":false`, "the model is told the manifest is not valid")
	require.Contains(t, toolText, "digest")
}

func TestDesignArchitecture_PromptTellsTheModelWhatToDoWithATagOnlyImage(t *testing.T) {
	// Arrange
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: designAnswer}}

	// Act
	_, err := a.design(t, a.designRequest(), "tok")

	// Assert
	require.NoError(t, err)
	system := a.llm.requests[0].System
	require.Contains(t, system, "digest", "the rule names the digest requirement")
	require.Contains(t, system, "release", "a tag-only image means the release block is left out")
}

func TestDesignArchitecture_PromptKeepsTheDesignAndTheLimitsToWhatWasAsked(t *testing.T) {
	// Arrange
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: designAnswer}}

	// Act
	_, err := a.design(t, a.designRequest(), "tok")

	// Assert
	require.NoError(t, err)
	system := a.llm.requests[0].System
	require.Contains(t, system, "did not ask for", "no component is added, and no limit reported, for something the requirements never named")
	require.Contains(t, system, "no kind provides", "a requested capability that no kind provides is reported, not dropped")
}

func TestDesignArchitecture_PromptTellsTheModelNotToTreatDisabledServicesAsALimit(t *testing.T) {
	// Arrange
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: designAnswer}}

	// Act
	_, err := a.design(t, a.designRequest(), "tok")

	// Assert
	require.NoError(t, err)
	system := a.llm.requests[0].System
	require.Contains(t, system, "not enabled", "the rule names the case it covers")
	require.Contains(t, system, "assumptions", "a service the user must enable is reported, not dropped")
}

func TestDesignArchitecture_ValidateToolIsPinnedToTheRequestScope(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	other := uuid.New().String()
	args := `{"manifest_yaml":"kind: Bucket","project_id":"` + other + `"}`
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: ai.ToolValidateManifest, Arguments: json.RawMessage(args)}}},
		{Text: designAnswer},
	}
	req := a.designRequest()
	req.EnvironmentId = uuid.New().String()

	_, err := a.design(t, req, "tok")

	require.NoError(t, err)
	require.Equal(t, a.project, designValidator.project, "the model cannot pick another project")
	require.Equal(t, req.EnvironmentId, designValidator.env)
}

func TestDesignArchitecture_ToolOutsideTheAllowlistIsNotRun(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "application_delete_application", Arguments: json.RawMessage(`{}`)}}},
		{Text: designAnswer},
	}

	_, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.Empty(t, a.connector.session.called)
}

func TestDesignArchitecture_MasksSecretsInRequirementsBeforeTheModel(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: designAnswer}}
	req := a.designRequest()
	req.Requirements = "web app, contact owner@example.com, token ghp_abcdefghijklmnopqrstuvwxyz0123456789"

	_, err := a.design(t, req, "tok")

	require.NoError(t, err)
	sent := a.llm.requests[0].Messages[0].Text
	require.NotContains(t, sent, "owner@example.com")
	require.NotContains(t, sent, "ghp_abcdefghijklmnopqrstuvwxyz0123456789")
}

func TestDesignArchitecture_ManifestWithASecretValueIsInvalidAndRedacted(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Valid: true, Plan: []*aiv1.DesignPlanEntry{{Kind: "Config", Name: "app", Action: "create"}}}
	const leaked = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	a.llm.responses = []*llm.Response{{Text: designReply("kind: Config\nspec:\n  env:\n    GITHUB: " + leaked)}}

	resp, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.False(t, resp.GetValid(), "a manifest carrying a secret value is never valid")
	require.Empty(t, resp.GetPlan())
	require.NotEmpty(t, resp.GetErrors())
	require.NotContains(t, resp.GetManifestYaml(), leaked)
	require.Contains(t, resp.GetManifestYaml(), "[REDACTED")
}

func TestDesignArchitecture_SecretRefIsNotMistakenForASecret(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	designValidator.result = ai.CheckResult{Valid: true}
	a.llm.responses = []*llm.Response{{Text: designReply("kind: Config\nspec:\n  secretRefs:\n    - {name: DB_PASSWORD, secret: db-password, version: 1}")}}

	resp, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.True(t, resp.GetValid())
	require.Contains(t, resp.GetManifestYaml(), "db-password")
}

func TestDesignArchitecture_PlaceholderImageDigestIsInvalidAndSaysSo(t *testing.T) {
	realDigest := "sha256:3b4c1f0e8a7d92c5e6f1a0b9d8c7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9"
	tests := []struct {
		name   string
		digest string
		valid  bool
	}{
		{"all zeros", "sha256:" + strings.Repeat("0", 64), false},
		{"repeated short pattern", "sha256:" + strings.Repeat("abcd", 16), false},
		{"wrong length", "sha256:abc123", false},
		{"real looking digest", realDigest, true},
	}
	t.Run("digest mentioned only in a comment", func(t *testing.T) {
		a := newDesignFixture(t, []string{ai.PermissionUse})
		a.seedCredential(t)
		designValidator.result = ai.CheckResult{Valid: true}
		a.llm.responses = []*llm.Response{{Text: designReply("kind: Application\n# add release.image: registry.example.com/shop/web@sha256:<digest> once known\nmetadata:\n  name: web # see sha256: note")}}

		resp, err := a.design(t, a.designRequest(), "tok")

		require.NoError(t, err)
		require.True(t, resp.GetValid(), "a comment is not an image reference")
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newDesignFixture(t, []string{ai.PermissionUse})
			a.seedCredential(t)
			designValidator.result = ai.CheckResult{Valid: true, Plan: []*aiv1.DesignPlanEntry{{Kind: "Application", Name: "web", Action: "create"}}}
			a.llm.responses = []*llm.Response{{Text: designReply("kind: Application\nrelease:\n  image: registry.example.com/shop/web@" + tt.digest)}}

			resp, err := a.design(t, a.designRequest(), "tok")

			require.NoError(t, err)
			require.Equal(t, tt.valid, resp.GetValid())
			if !tt.valid {
				require.Empty(t, resp.GetPlan())
				require.Contains(t, strings.Join(resp.GetErrors(), " "), "digest")
			}
		})
	}
}

func TestDesignArchitecture_InjectedInstructionInToolOutputCannotRunOtherTools(t *testing.T) {
	a := newDesignFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "application_delete_application", Arguments: json.RawMessage(`{}`)}}},
		{Text: designAnswer},
	}

	_, err := a.design(t, a.designRequest(), "tok")

	require.NoError(t, err)
	require.Empty(t, a.connector.session.called)
}
