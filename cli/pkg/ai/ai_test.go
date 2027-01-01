package ai_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type mockServer struct {
	aiv1.UnimplementedAiServiceServer
	create    func(*aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error)
	update    func(*aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error)
	del       func(*aiv1.DeleteAiCredentialRequest) error
	setEnable func(*aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error)
	get       func(*aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error)
	list      func(*aiv1.ListAiCredentialsRequest) ([]*aiv1.AiCredential, error)
	verify    func(*aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error)
	effective func(*aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error)
	analyze   func(*aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error)
	design    func(*aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error)
	usage     func(*aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error)
	chat      func(*aiv1.ChatRequest, aiv1.AiService_ChatServer) error
}

func (m *mockServer) CreateAiCredential(_ context.Context, r *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.create(r)
}
func (m *mockServer) UpdateAiCredential(_ context.Context, r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.update(r)
}
func (m *mockServer) DeleteAiCredential(_ context.Context, r *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteAiCredentialResponse, error) {
	return &aiv1.DeleteAiCredentialResponse{}, m.del(r)
}
func (m *mockServer) SetAiCredentialEnabled(_ context.Context, r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	return m.setEnable(r)
}
func (m *mockServer) GetAiCredential(_ context.Context, r *aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error) {
	if m.get == nil {
		return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId, Etag: "e1"}, nil
	}
	return m.get(r)
}
func (m *mockServer) ListAiCredentials(_ context.Context, r *aiv1.ListAiCredentialsRequest) (*aiv1.ListAiCredentialsResponse, error) {
	creds, err := m.list(r)
	return &aiv1.ListAiCredentialsResponse{Credentials: creds}, err
}
func (m *mockServer) VerifyAiCredential(_ context.Context, r *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.verify(r)
}
func (m *mockServer) GetEffectiveAiCredential(_ context.Context, r *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error) {
	return m.effective(r)
}
func (m *mockServer) AnalyzeFailure(_ context.Context, r *aiv1.AnalyzeFailureRequest) (*aiv1.AiRun, error) {
	res, err := m.analyze(r)
	if err != nil {
		return nil, err
	}
	return &aiv1.AiRun{
		AiRunId: "run-1",
		Status:  &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		Result:  &aiv1.AiRun_Analysis{Analysis: res},
	}, nil
}

func (m *mockServer) GetAiUsage(_ context.Context, r *aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error) {
	return m.usage(r)
}

func sampleCredential() *aiv1.AiCredential {
	return &aiv1.AiCredential{
		AiCredentialId: "c-1",
		Scope:          aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT,
		ScopeId:        "proj-1",
		Provider:       aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE,
		BaseUrl:        "https://llm.example.com/v1",
		ApiKeySet:      true,
		FastModel:      "fast-m",
		SmartModel:     "smart-m",
		Enabled:        true,
		Warnings:       []string{"model fast-m may not support tool use"},
	}
}

func TestCredentialsCreate_ReadsKeyFromStdinAndNeverPrintsIt(t *testing.T) {
	// Arrange
	var got *aiv1.CreateAiCredentialRequest
	f, stdout := newTestFactory(t, &mockServer{create: func(r *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return sampleCredential(), nil
	}}, "  sk-very-secret\n")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "create", "--project", "proj-1",
		"--provider", "openai-compatible", "--base-url", "https://llm.example.com/v1",
		"--fast-model", "fast-m", "--smart-model", "smart-m", "--api-key-stdin")

	// Assert
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got.ApiKey != "sk-very-secret" || got.Scope != aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT ||
		got.ScopeId != "proj-1" || got.Provider != aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE ||
		got.BaseUrl != "https://llm.example.com/v1" || got.FastModel != "fast-m" || got.SmartModel != "smart-m" {
		t.Errorf("request = %v", got)
	}
	out := stdout.String()
	if strings.Contains(out, "sk-very-secret") {
		t.Errorf("output leaks the API key: %q", out)
	}
	if !strings.Contains(out, "c-1") || !strings.Contains(out, "may not support tool use") {
		t.Errorf("output = %q, want the credential and its warning", out)
	}
}

func TestCredentialsCreate_OrganizationScope(t *testing.T) {
	// Arrange
	var got *aiv1.CreateAiCredentialRequest
	f, stdout := newTestFactory(t, &mockServer{create: func(r *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return sampleCredential(), nil
	}}, "key\n")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "create", "--organization", "org-1",
		"--provider", "anthropic", "--fast-model", "f", "--smart-model", "s", "--api-key-stdin")

	// Assert
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got.Scope != aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION || got.ScopeId != "org-1" ||
		got.Provider != aiv1.AiProvider_AI_PROVIDER_ANTHROPIC {
		t.Errorf("request = %v", got)
	}
}

func TestCredentialsCreate_RejectsBadInputWithoutCallingTheServer(t *testing.T) {
	create := []string{"ai", "credentials", "create", "--fast-model", "f", "--smart-model", "s"}
	with := func(extra ...string) []string { return append(append([]string{}, create...), extra...) }
	cases := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"no scope", with("--provider", "anthropic", "--api-key-stdin"), "key"},
		{"both scopes", with("--project", "p", "--organization", "o", "--provider", "anthropic", "--api-key-stdin"), "key"},
		{"unknown provider", with("--project", "p", "--provider", "gpt", "--api-key-stdin"), "key"},
		{"empty key on stdin", with("--project", "p", "--provider", "anthropic", "--api-key-stdin"), "  \n"},
		{"no key source", with("--project", "p", "--provider", "anthropic"), "key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			called := false
			f, stdout := newTestFactory(t, &mockServer{create: func(*aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
				called = true
				return sampleCredential(), nil
			}}, tc.stdin)

			// Act
			err := execAICommand(t, f, stdout, tc.args...)

			// Assert
			if err == nil || called {
				t.Errorf("err = %v, called = %v; want a local error and no RPC", err, called)
			}
		})
	}
}

func TestCredentialsUpdate_EmptyKeyFlagKeepsStoredKey(t *testing.T) {
	// Arrange
	var got *aiv1.UpdateAiCredentialRequest
	f, stdout := newTestFactory(t, &mockServer{update: func(r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return sampleCredential(), nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "update", "c-1", "--fast-model", "f2", "--smart-model", "s2", "--base-url", "https://x.example.com")

	// Assert
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.AiCredentialId != "c-1" || got.Resource.Etag != "e1" || got.Resource.ApiKey != "" || got.Resource.FastModel != "f2" || got.Resource.SmartModel != "s2" || got.Resource.BaseUrl != "https://x.example.com" || slices.Contains(got.UpdateMask.Paths, "api_key") {
		t.Errorf("request = %v", got)
	}
}

func TestCredentialsUpdate_ReplacesKeyFromStdin(t *testing.T) {
	// Arrange
	var got *aiv1.UpdateAiCredentialRequest
	f, stdout := newTestFactory(t, &mockServer{update: func(r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return sampleCredential(), nil
	}}, "new-key\n")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "update", "c-1", "--fast-model", "f", "--smart-model", "s", "--api-key-stdin")

	// Assert
	if err != nil || got.Resource.ApiKey != "new-key" || !slices.Contains(got.UpdateMask.Paths, "api_key") {
		t.Errorf("err = %v, request = %v", err, got)
	}
}

func TestCredentialsList_ByOrganization(t *testing.T) {
	// Arrange
	var got *aiv1.ListAiCredentialsRequest
	f, stdout := newTestFactory(t, &mockServer{list: func(r *aiv1.ListAiCredentialsRequest) ([]*aiv1.AiCredential, error) {
		got = r
		return []*aiv1.AiCredential{sampleCredential()}, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "list", "--organization", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got.Scope != aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION || got.ScopeId != "org-1" {
		t.Errorf("request = %v", got)
	}
	for _, want := range []string{"ID", "PROVIDER", "c-1", "openai-compatible", "fast-m", "smart-m"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func TestCredentialsGet_JSONHasNoKeyField(t *testing.T) {
	// Arrange
	cred := sampleCredential()
	cred.LastVerifyTime = timestamppb.Now()
	f, stdout := newTestFactory(t, &mockServer{get: func(*aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error) {
		return cred, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "get", "c-1", "-o", "json")

	// Assert
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, `"apiKeySet": true`) || strings.Contains(strings.ToLower(out), `"apikey":`) {
		t.Errorf("json = %s", out)
	}
}

func TestCredentialsDelete_YesSkipsPromptAndSendsID(t *testing.T) {
	// Arrange
	var got string
	f, stdout := newTestFactory(t, &mockServer{del: func(r *aiv1.DeleteAiCredentialRequest) error {
		got = r.AiCredentialId
		return nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "delete", "c-1", "--yes")

	// Assert
	if err != nil || got != "c-1" || !strings.Contains(stdout.String(), "c-1") {
		t.Errorf("err = %v, id = %q, out = %q", err, got, stdout.String())
	}
}

func TestCredentialsEnableDisable_SendFlag(t *testing.T) {
	for _, tc := range []struct {
		verb string
		want bool
	}{{"enable", true}, {"disable", false}} {
		t.Run(tc.verb, func(t *testing.T) {
			// Arrange
			var got *aiv1.SetAiCredentialEnabledRequest
			f, stdout := newTestFactory(t, &mockServer{setEnable: func(r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
				got = r
				return sampleCredential(), nil
			}}, "")

			// Act
			err := execAICommand(t, f, stdout, "ai", "credentials", tc.verb, "c-1")

			// Assert
			if err != nil || got.AiCredentialId != "c-1" || got.Enabled != tc.want {
				t.Errorf("err = %v, request = %v", err, got)
			}
		})
	}
}

func TestCredentialsVerify_ShowsProviderFailureAsStatus(t *testing.T) {
	// Arrange
	cred := sampleCredential()
	cred.LastError = "provider returned 401"
	f, stdout := newTestFactory(t, &mockServer{verify: func(*aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
		return cred, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "credentials", "verify", "c-1")

	// Assert
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !strings.Contains(stdout.String(), "provider returned 401") {
		t.Errorf("output = %q, want the last error", stdout.String())
	}
}

func TestStatus_ReportsAvailabilityAndSource(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &mockServer{effective: func(r *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error) {
		return &aiv1.GetEffectiveAiCredentialResponse{
			Available: true, SourceScope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION,
			Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, FastModel: "f", SmartModel: "s",
		}, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "status", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, want := range []string{"true", "organization", "anthropic"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func TestAnalyze_PrintsDiagnosisAndSendsTarget(t *testing.T) {
	// Arrange
	var got *aiv1.AnalyzeFailureRequest
	f, stdout := newTestFactory(t, &mockServer{analyze: func(r *aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error) {
		got = r
		return &aiv1.AnalyzeFailureResult{
			Summary:       "build failed",
			ProbableCause: "missing module",
			Evidence:      []*aiv1.AnalyzeFailureEvidence{{Source: "build_get_build_logs", Excerpt: "cannot find module x"}},
			Suggestions:   []string{"add x to go.mod"},
		}, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "analyze", "--project", "proj-1", "--environment", "env-1", "--build", "b-1")

	// Assert
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.GetBuildId() != "b-1" {
		t.Errorf("request = %v", got)
	}
	for _, want := range []string{"build failed", "missing module", "build_get_build_logs", "cannot find module x", "add x to go.mod"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func TestAnalyze_RequiresExactlyOneTarget(t *testing.T) {
	cases := map[string][]string{
		"none": {},
		"two":  {"--build", "b", "--release", "r"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			called := false
			f, stdout := newTestFactory(t, &mockServer{analyze: func(*aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error) {
				called = true
				return &aiv1.AnalyzeFailureResult{}, nil
			}}, "")
			args := append([]string{"ai", "analyze", "--project", "p", "--environment", "e"}, extra...)

			// Act
			err := execAICommand(t, f, stdout, args...)

			// Assert
			if err == nil || called {
				t.Errorf("err = %v, called = %v; want a local error and no RPC", err, called)
			}
		})
	}
}

func TestUsage_PrintsRowsAndSendsDays(t *testing.T) {
	// Arrange
	var got *aiv1.GetAiUsageRequest
	f, stdout := newTestFactory(t, &mockServer{usage: func(r *aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error) {
		got = r
		return &aiv1.GetAiUsageResponse{Days: []*aiv1.AiUsageDay{{
			DayStartTime: timestamppb.New(time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)), Feature: "analyze_failure",
			InputTokens: 1200, OutputTokens: 340, Requests: 3,
		}}}, nil
	}}, "")

	// Act
	err := execAICommand(t, f, stdout, "ai", "usage", "--project", "proj-1", "--days", "7")

	// Assert
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if got.ProjectId != "proj-1" || got.Days != 7 {
		t.Errorf("request = %v", got)
	}
	for _, want := range []string{"2026-10-30", "analyze_failure", "1200", "340", "3"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func (m *mockServer) Chat(r *aiv1.ChatRequest, s aiv1.AiService_ChatServer) error {
	return m.chat(r, s)
}

func (m *mockServer) DesignArchitecture(_ context.Context, r *aiv1.DesignArchitectureRequest) (*aiv1.AiRun, error) {
	res, err := m.design(r)
	if err != nil {
		return nil, err
	}
	return &aiv1.AiRun{
		AiRunId: "run-1",
		Status:  &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
		Result:  &aiv1.AiRun_Design{Design: res},
	}, nil
}

func validDesign() *aiv1.DesignArchitectureResult {
	return &aiv1.DesignArchitectureResult{
		Summary:      "web app with a bucket",
		DesignNotes:  []string{"secrets go through valueFrom"},
		ManifestYaml: "kind: Bucket\nname: images\n",
		Plan:         []*aiv1.DesignPlanEntry{{Kind: "Bucket", Name: "images", Action: "create"}},
		Unsupported:  []string{"GPU"},
		Assumptions:  []string{"PostgreSQL 16"},
		Valid:        true,
	}
}

func TestDesign_ReadsRequirementsFromStdinAndPrintsOnlyTheManifestToStdout(t *testing.T) {
	// Arrange
	var got *aiv1.DesignArchitectureRequest
	f, stdout := newTestFactory(t, &mockServer{design: func(r *aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error) {
		got = r
		return validDesign(), nil
	}}, "a web app with images\n")
	var stderr bytes.Buffer
	f.IOStreams.ErrOut = &stderr

	// Act
	err := execAICommand(t, f, stdout, "ai", "design", "--project", "proj-1", "--environment", "env-1", "-f", "-")

	// Assert
	if err != nil {
		t.Fatalf("design: %v", err)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.Requirements != "a web app with images\n" {
		t.Errorf("request = %v", got)
	}
	if stdout.String() != "kind: Bucket\nname: images\n" {
		t.Errorf("stdout = %q, want only the manifest so it can be piped to apply", stdout.String())
	}
	for _, want := range []string{"web app with a bucket", "GPU", "PostgreSQL 16", "Bucket", "create", "valueFrom"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr %q missing %q", stderr.String(), want)
		}
	}
}

func TestDesign_InvalidResultFailsAndPrintsNoManifest(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &mockServer{design: func(*aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error) {
		return &aiv1.DesignArchitectureResult{ManifestYaml: "kind: Bad", Errors: []string{"unknown kind Bad"}}, nil
	}}, "x")
	var stderr bytes.Buffer
	f.IOStreams.ErrOut = &stderr

	// Act
	err := execAICommand(t, f, stdout, "ai", "design", "--project", "p", "-f", "-")

	// Assert
	if err == nil {
		t.Fatal("want an error for a manifest that failed validation")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "unknown kind Bad") {
		t.Errorf("stderr %q missing the validation error", stderr.String())
	}
}

func TestDesign_RejectsEmptyRequirementsBeforeTheCall(t *testing.T) {
	// Arrange
	called := false
	f, stdout := newTestFactory(t, &mockServer{design: func(*aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error) {
		called = true
		return validDesign(), nil
	}}, "  \n")

	// Act
	err := execAICommand(t, f, stdout, "ai", "design", "--project", "p", "-f", "-")

	// Assert
	if err == nil || called {
		t.Errorf("err = %v, called = %v; want an error and no call", err, called)
	}
}
