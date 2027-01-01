package ai_test

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/ai"
)

type mockServer struct {
	aiv1.UnimplementedAiServiceServer
	create    func(context.Context, *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error)
	update    func(context.Context, *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error)
	del       func(context.Context, *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteAiCredentialResponse, error)
	setEnable func(context.Context, *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error)
	get       func(context.Context, *aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error)
	list      func(context.Context, *aiv1.ListAiCredentialsRequest) (*aiv1.ListAiCredentialsResponse, error)
	verify    func(context.Context, *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error)
	effective func(context.Context, *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error)
	analyze   func(context.Context, *aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error)
	design    func(context.Context, *aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error)
	usage     func(*aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error)
	chat      func(*aiv1.ChatRequest, aiv1.AiService_ChatServer) error
	// start, when set, is what AnalyzeFailure answers, and getRun what
	// GetAiRun answers afterwards.
	start  *aiv1.AiRun
	getRun func(*aiv1.GetAiRunRequest) (*aiv1.AiRun, error)
}

func (m *mockServer) CreateAiCredential(ctx context.Context, r *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.create(ctx, r)
}
func (m *mockServer) UpdateAiCredential(ctx context.Context, r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.update(ctx, r)
}
func (m *mockServer) DeleteAiCredential(ctx context.Context, r *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteAiCredentialResponse, error) {
	return m.del(ctx, r)
}
func (m *mockServer) SetAiCredentialEnabled(ctx context.Context, r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	return m.setEnable(ctx, r)
}
func (m *mockServer) GetAiCredential(ctx context.Context, r *aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.get(ctx, r)
}
func (m *mockServer) ListAiCredentials(ctx context.Context, r *aiv1.ListAiCredentialsRequest) (*aiv1.ListAiCredentialsResponse, error) {
	return m.list(ctx, r)
}
func (m *mockServer) VerifyAiCredential(ctx context.Context, r *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	return m.verify(ctx, r)
}
func (m *mockServer) GetEffectiveAiCredential(ctx context.Context, r *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error) {
	return m.effective(ctx, r)
}
func (m *mockServer) AnalyzeFailure(ctx context.Context, r *aiv1.AnalyzeFailureRequest) (*aiv1.AiRun, error) {
	if m.start != nil {
		return m.start, nil
	}
	res, err := m.analyze(ctx, r)
	if err != nil {
		return nil, err
	}
	return availableRun(&aiv1.AiRun{Result: &aiv1.AiRun_Analysis{Analysis: res}}), nil
}

func (m *mockServer) DesignArchitecture(ctx context.Context, r *aiv1.DesignArchitectureRequest) (*aiv1.AiRun, error) {
	res, err := m.design(ctx, r)
	if err != nil {
		return nil, err
	}
	return availableRun(&aiv1.AiRun{Result: &aiv1.AiRun_Design{Design: res}}), nil
}

func (m *mockServer) GetAiRun(_ context.Context, r *aiv1.GetAiRunRequest) (*aiv1.AiRun, error) {
	return m.getRun(r)
}

func availableRun(run *aiv1.AiRun) *aiv1.AiRun {
	run.AiRunId = "run-1"
	run.Status = &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}
	return run
}

func TestCreateCredential_SendsAllFieldsAndReturnsCredential(t *testing.T) {
	// Arrange
	var got *aiv1.CreateAiCredentialRequest
	client := newTestClient(t, &mockServer{create: func(_ context.Context, r *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return &aiv1.AiCredential{AiCredentialId: "c-1", ApiKeySet: true}, nil
	}})

	// Act
	cred, err := client.CreateCredential(context.Background(), ai.CreateCredentialInput{
		Scope:      aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT,
		ScopeID:    "proj-1",
		Provider:   aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE,
		BaseURL:    "https://llm.example.com/v1",
		APIKey:     "sk-secret",
		FastModel:  "fast",
		SmartModel: "smart",
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateCredential: %v", err)
	}
	if cred.AiCredentialId != "c-1" {
		t.Errorf("id = %q, want c-1", cred.AiCredentialId)
	}
	if got.ScopeId != "proj-1" || got.Provider != aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE ||
		got.BaseUrl != "https://llm.example.com/v1" || got.ApiKey != "sk-secret" ||
		got.FastModel != "fast" || got.SmartModel != "smart" ||
		got.Scope != aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT {
		t.Errorf("request = %v", got)
	}
}

func TestUpdateCredential_EmptyAPIKeyIsSentAsEmptyToKeepTheStoredKey(t *testing.T) {
	// Arrange
	var got *aiv1.UpdateAiCredentialRequest
	client := newTestClient(t, &mockServer{update: func(_ context.Context, r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
		got = r
		return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId}, nil
	}})

	// Act
	_, err := client.UpdateCredential(context.Background(), ai.UpdateCredentialInput{ID: "c-1", FastModel: "f", SmartModel: "s"})

	// Assert
	if err != nil {
		t.Fatalf("UpdateCredential: %v", err)
	}
	if got.AiCredentialId != "c-1" || got.Resource.ApiKey != "" || got.Resource.FastModel != "f" || got.Resource.SmartModel != "s" || slices.Contains(got.UpdateMask.Paths, "api_key") {
		t.Errorf("request = %v", got)
	}
}

func TestDeleteCredential_SendsID(t *testing.T) {
	// Arrange
	var got string
	client := newTestClient(t, &mockServer{del: func(_ context.Context, r *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteAiCredentialResponse, error) {
		got = r.AiCredentialId
		return &aiv1.DeleteAiCredentialResponse{}, nil
	}})

	// Act
	err := client.DeleteCredential(context.Background(), "c-1")

	// Assert
	if err != nil || got != "c-1" {
		t.Errorf("err = %v, id = %q", err, got)
	}
}

func TestSetCredentialEnabled_SendsFlag(t *testing.T) {
	// Arrange
	var got *aiv1.SetAiCredentialEnabledRequest
	client := newTestClient(t, &mockServer{setEnable: func(_ context.Context, r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
		got = r
		return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId, Enabled: r.Enabled}, nil
	}})

	// Act
	cred, err := client.SetCredentialEnabled(context.Background(), "c-1", true)

	// Assert
	if err != nil || !cred.Enabled || got.AiCredentialId != "c-1" {
		t.Errorf("err = %v, cred = %v, req = %v", err, cred, got)
	}
}

func TestGetAndVerifyCredential_SendID(t *testing.T) {
	// Arrange
	var getID, verifyID string
	client := newTestClient(t, &mockServer{
		get: func(_ context.Context, r *aiv1.GetAiCredentialRequest) (*aiv1.AiCredential, error) {
			getID = r.AiCredentialId
			return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId}, nil
		},
		verify: func(_ context.Context, r *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
			verifyID = r.AiCredentialId
			return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId, LastError: "boom"}, nil
		},
	})

	// Act
	_, errGet := client.GetCredential(context.Background(), "c-1")
	verified, errVerify := client.VerifyCredential(context.Background(), "c-2")

	// Assert
	if errGet != nil || errVerify != nil {
		t.Fatalf("errs = %v, %v", errGet, errVerify)
	}
	if getID != "c-1" || verifyID != "c-2" || verified.LastError != "boom" {
		t.Errorf("getID = %q, verifyID = %q, verified = %v", getID, verifyID, verified)
	}
}

func TestListCredentials_ReturnsCredentials(t *testing.T) {
	// Arrange
	var got *aiv1.ListAiCredentialsRequest
	client := newTestClient(t, &mockServer{list: func(_ context.Context, r *aiv1.ListAiCredentialsRequest) (*aiv1.ListAiCredentialsResponse, error) {
		got = r
		return &aiv1.ListAiCredentialsResponse{Credentials: []*aiv1.AiCredential{{AiCredentialId: "c-1"}}}, nil
	}})

	// Act
	creds, err := client.ListCredentials(context.Background(), aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION, "org-1")

	// Assert
	if err != nil {
		t.Fatalf("ListCredentials: %v", err)
	}
	if len(creds) != 1 || creds[0].AiCredentialId != "c-1" || got.ScopeId != "org-1" ||
		got.Scope != aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION {
		t.Errorf("creds = %v, req = %v", creds, got)
	}
}

func TestGetEffectiveCredential_ReturnsResolution(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{effective: func(_ context.Context, r *aiv1.GetEffectiveAiCredentialRequest) (*aiv1.GetEffectiveAiCredentialResponse, error) {
		return &aiv1.GetEffectiveAiCredentialResponse{Available: r.ProjectId == "proj-1"}, nil
	}})

	// Act
	resp, err := client.GetEffectiveCredential(context.Background(), "proj-1")

	// Assert
	if err != nil || !resp.Available {
		t.Errorf("err = %v, resp = %v", err, resp)
	}
}

func (m *mockServer) GetAiUsage(_ context.Context, r *aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error) {
	return m.usage(r)
}

func TestGetUsage_SendsProjectAndDays(t *testing.T) {
	// Arrange
	var got *aiv1.GetAiUsageRequest
	client := newTestClient(t, &mockServer{usage: func(r *aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error) {
		got = r
		return &aiv1.GetAiUsageResponse{Days: []*aiv1.AiUsageDay{{Feature: "analyze_failure", Requests: 2}}}, nil
	}})

	// Act
	resp, err := client.GetUsage(context.Background(), "proj-1", 7)

	// Assert
	if err != nil || len(resp.Days) != 1 || resp.Days[0].Requests != 2 {
		t.Fatalf("err = %v, resp = %v", err, resp)
	}
	if got.ProjectId != "proj-1" || got.Days != 7 {
		t.Errorf("request = %v", got)
	}
}

func TestAnalyzeFailure_SendsExactlyOneTarget(t *testing.T) {
	cases := []struct {
		name   string
		target ai.FailureTarget
		check  func(*aiv1.AnalyzeFailureRequest) bool
	}{
		{"build", ai.BuildTarget("b-1"), func(r *aiv1.AnalyzeFailureRequest) bool { return r.GetBuildId() == "b-1" }},
		{"release", ai.ReleaseTarget("r-1"), func(r *aiv1.AnalyzeFailureRequest) bool { return r.GetReleaseId() == "r-1" }},
		{"application", ai.ApplicationTarget("a-1"), func(r *aiv1.AnalyzeFailureRequest) bool { return r.GetApplicationId() == "a-1" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			var got *aiv1.AnalyzeFailureRequest
			client := newTestClient(t, &mockServer{analyze: func(_ context.Context, r *aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error) {
				got = r
				return &aiv1.AnalyzeFailureResult{Summary: "s"}, nil
			}})

			// Act
			resp, err := client.AnalyzeFailure(context.Background(), "proj-1", "env-1", tc.target)

			// Assert
			if err != nil || resp.Summary != "s" {
				t.Fatalf("err = %v, resp = %v", err, resp)
			}
			if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || !tc.check(got) {
				t.Errorf("request = %v", got)
			}
		})
	}
}

func TestAnalyzeFailure_ZeroTargetIsRejectedBeforeTheCall(t *testing.T) {
	// Arrange
	called := false
	client := newTestClient(t, &mockServer{analyze: func(context.Context, *aiv1.AnalyzeFailureRequest) (*aiv1.AnalyzeFailureResult, error) {
		called = true
		return &aiv1.AnalyzeFailureResult{}, nil
	}})

	// Act
	_, err := client.AnalyzeFailure(context.Background(), "proj-1", "env-1", ai.FailureTarget{})

	// Assert
	if err == nil || called {
		t.Errorf("err = %v, called = %v; want a local error and no RPC", err, called)
	}
}

func TestCreateCredential_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{create: func(context.Context, *aiv1.CreateAiCredentialRequest) (*aiv1.AiCredential, error) {
		return nil, status.Error(codes.PermissionDenied, "no")
	}})

	// Act
	_, err := client.CreateCredential(context.Background(), ai.CreateCredentialInput{})

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func (m *mockServer) Chat(r *aiv1.ChatRequest, stream aiv1.AiService_ChatServer) error {
	return m.chat(r, stream)
}

func TestChat_YieldsEventsInOrderAndSendsHistory(t *testing.T) {
	// Arrange
	var got *aiv1.ChatRequest
	client := newTestClient(t, &mockServer{chat: func(r *aiv1.ChatRequest, s aiv1.AiService_ChatServer) error {
		got = r
		for _, ev := range []*aiv1.ChatEvent{
			{Event: &aiv1.ChatEvent_ToolCall{ToolCall: &aiv1.ChatToolCall{Tool: "build_list_builds"}}},
			{Event: &aiv1.ChatEvent_ToolResult{ToolResult: &aiv1.ChatToolResult{Tool: "build_list_builds"}}},
			{Event: &aiv1.ChatEvent_Done{Done: &aiv1.ChatDone{Text: "answer", InputTokens: 10, OutputTokens: 5}}},
		} {
			if err := s.Send(ev); err != nil {
				return err
			}
		}
		return nil
	}})
	history := []*aiv1.ChatMessage{{Role: aiv1.ChatRole_CHAT_ROLE_USER, Text: "why?"}}

	// Act
	var events []*aiv1.ChatEvent
	for ev, err := range client.Chat(context.Background(), "proj-1", history) {
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		events = append(events, ev)
	}

	// Assert
	if got.ProjectId != "proj-1" || len(got.Messages) != 1 || got.Messages[0].Text != "why?" {
		t.Errorf("request = %v", got)
	}
	if len(events) != 3 || events[0].GetToolCall().GetTool() != "build_list_builds" || events[2].GetDone().GetText() != "answer" {
		t.Errorf("events = %v", events)
	}
}

func TestChat_SurfacesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{chat: func(*aiv1.ChatRequest, aiv1.AiService_ChatServer) error {
		return status.Error(codes.PermissionDenied, "no ai.models.use")
	}})

	// Act
	var gotErr error
	for _, err := range client.Chat(context.Background(), "p", nil) {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Errorf("err = %v, want PermissionDenied", gotErr)
	}
}

func TestChat_StopsWhenCallerBreaks(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{chat: func(_ *aiv1.ChatRequest, s aiv1.AiService_ChatServer) error {
		for range 100 {
			if err := s.Send(&aiv1.ChatEvent{Event: &aiv1.ChatEvent_Text{Text: "x"}}); err != nil {
				return err
			}
		}
		return nil
	}})

	// Act
	n := 0
	for _, err := range client.Chat(context.Background(), "p", nil) {
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		n++
		break
	}

	// Assert
	if n != 1 {
		t.Errorf("n = %d, want 1", n)
	}
}

func TestDesignArchitecture_SendsScopeAndRequirementsAndReturnsTheResult(t *testing.T) {
	// Arrange
	var got *aiv1.DesignArchitectureRequest
	client := newTestClient(t, &mockServer{design: func(_ context.Context, r *aiv1.DesignArchitectureRequest) (*aiv1.DesignArchitectureResult, error) {
		got = r
		return &aiv1.DesignArchitectureResult{Summary: "s", ManifestYaml: "kind: Bucket", Valid: true}, nil
	}})

	// Act
	resp, err := client.DesignArchitecture(context.Background(), "proj-1", "env-1", "a web app")

	// Assert
	if err != nil {
		t.Fatalf("DesignArchitecture: %v", err)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.Requirements != "a web app" {
		t.Errorf("request = %v", got)
	}
	if resp.ManifestYaml != "kind: Bucket" || !resp.Valid {
		t.Errorf("response = %v", resp)
	}
}
