package ai_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

const secretKey = "sk-super-secret-value"

type fakeOperator struct {
	aiv1.UnimplementedAiOperatorServiceServer
	created  *aiv1.CreateOperatorAiCredentialRequest
	updated  *aiv1.UpdateAiCredentialRequest
	deleted  string
	enabled  *aiv1.SetAiCredentialEnabledRequest
	verified string
	calls    int
}

func operatorCred(id string) *aiv1.AiCredential {
	return &aiv1.AiCredential{
		AiCredentialId: id, Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR,
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKeySet: true,
		FastModel: "fast", SmartModel: "smart", Enabled: true,
	}
}

func (f *fakeOperator) CreateOperatorAiCredential(_ context.Context, r *aiv1.CreateOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.calls++
	f.created = r
	return operatorCred("c1"), nil
}

func (f *fakeOperator) UpdateOperatorAiCredential(_ context.Context, r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.calls++
	f.updated = r
	return operatorCred(r.AiCredentialId), nil
}

func (f *fakeOperator) DeleteOperatorAiCredential(_ context.Context, r *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteOperatorAiCredentialResponse, error) {
	f.calls++
	f.deleted = r.AiCredentialId
	return &aiv1.DeleteOperatorAiCredentialResponse{}, nil
}

func (f *fakeOperator) SetOperatorAiCredentialEnabled(_ context.Context, r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	f.calls++
	f.enabled = r
	c := operatorCred(r.AiCredentialId)
	c.Enabled = r.Enabled
	return c, nil
}

func (f *fakeOperator) GetOperatorAiCredential(context.Context, *aiv1.GetOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.calls++
	return operatorCred("c1"), nil
}

func (f *fakeOperator) VerifyOperatorAiCredential(_ context.Context, r *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.calls++
	f.verified = r.AiCredentialId
	c := operatorCred(r.AiCredentialId)
	c.LastError = "provider said no"
	return c, nil
}

func TestCreate_ReadsKeyFromStdinAndNeverPrintsIt(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, secretKey+"\n")

	err := execCommand(t, f, out, "ai", "credentials", "create",
		"--provider", "anthropic", "--fast-model", "fast", "--smart-model", "smart", "--api-key-stdin")

	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if srv.created.ApiKey != secretKey || srv.created.Provider != aiv1.AiProvider_AI_PROVIDER_ANTHROPIC {
		t.Errorf("request = %v", srv.created)
	}
	if strings.Contains(out.String(), secretKey) {
		t.Errorf("output leaks the key: %s", out.String())
	}
	if !strings.Contains(out.String(), "operator") {
		t.Errorf("output = %q, want the operator scope", out.String())
	}
}

func TestCreate_RejectsBadInputWithoutCallingTheServer(t *testing.T) {
	tests := map[string]struct {
		stdin string
		args  []string
	}{
		"no stdin flag":    {secretKey, []string{"--provider", "anthropic", "--fast-model", "f", "--smart-model", "s"}},
		"empty stdin":      {"  \n", []string{"--provider", "anthropic", "--fast-model", "f", "--smart-model", "s", "--api-key-stdin"}},
		"unknown provider": {secretKey, []string{"--provider", "bedrock", "--fast-model", "f", "--smart-model", "s", "--api-key-stdin"}},
		"key as a flag":    {secretKey, []string{"--provider", "anthropic", "--fast-model", "f", "--smart-model", "s", "--api-key", secretKey}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			srv := &fakeOperator{}
			f, out := newTestFactory(t, srv, tc.stdin)

			err := execCommand(t, f, out, append([]string{"ai", "credentials", "create"}, tc.args...)...)

			if err == nil {
				t.Fatal("expected an error")
			}
			if srv.calls != 0 {
				t.Errorf("server was called %d times", srv.calls)
			}
		})
	}
}

func TestUpdate_EmptyKeyFlagKeepsStoredKey(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, "")

	err := execCommand(t, f, out, "ai", "credentials", "update", "c1", "--fast-model", "f2", "--smart-model", "s2")

	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if srv.updated.AiCredentialId != "c1" || srv.updated.Resource.ApiKey != "" || srv.updated.Resource.FastModel != "f2" || slices.Contains(srv.updated.UpdateMask.Paths, "api_key") {
		t.Errorf("request = %v", srv.updated)
	}
}

func TestUpdate_ReplacesKeyFromStdin(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, secretKey)

	err := execCommand(t, f, out, "ai", "credentials", "update", "c1", "--fast-model", "f", "--smart-model", "s", "--api-key-stdin")

	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if srv.updated.Resource.ApiKey != secretKey || !slices.Contains(srv.updated.UpdateMask.Paths, "api_key") {
		t.Errorf("ApiKey = %q, mask = %v", srv.updated.Resource.ApiKey, srv.updated.UpdateMask.Paths)
	}
	if strings.Contains(out.String(), secretKey) {
		t.Errorf("output leaks the key")
	}
}

func TestGet_JSONHasNoKeyField(t *testing.T) {
	f, out := newTestFactory(t, &fakeOperator{}, "")

	if err := execCommand(t, f, out, "ai", "credentials", "get", "-o", "json"); err != nil {
		t.Fatalf("get: %v", err)
	}

	s := out.String()
	if !strings.Contains(s, `"apiKeySet"`) || strings.Contains(s, `"apiKey"`) {
		t.Errorf("json = %s", s)
	}
}

func TestDelete_YesSkipsPromptAndSendsID(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, "")

	if err := execCommand(t, f, out, "ai", "credentials", "delete", "c1", "--yes"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if srv.deleted != "c1" {
		t.Errorf("deleted = %q", srv.deleted)
	}
}

func TestDelete_YesProceedsWithoutPrompt(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, "")

	if err := execCommand(t, f, out, "ai", "credentials", "delete", "c1", "--yes"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if srv.deleted != "c1" || strings.Contains(out.String(), "[y/N]") {
		t.Errorf("deleted=%q out=%q (non-interactive runs skip the prompt, like every other command)", srv.deleted, out.String())
	}
}

func TestEnableDisable_SendFlag(t *testing.T) {
	for verb, want := range map[string]bool{"enable": true, "disable": false} {
		srv := &fakeOperator{}
		f, out := newTestFactory(t, srv, "")

		if err := execCommand(t, f, out, "ai", "credentials", verb, "c1"); err != nil {
			t.Fatalf("%s: %v", verb, err)
		}

		if srv.enabled.AiCredentialId != "c1" || srv.enabled.Enabled != want {
			t.Errorf("%s: request = %v", verb, srv.enabled)
		}
	}
}

func TestVerify_ShowsProviderFailureAsStatus(t *testing.T) {
	srv := &fakeOperator{}
	f, out := newTestFactory(t, srv, "")

	if err := execCommand(t, f, out, "ai", "credentials", "verify", "c1"); err != nil {
		t.Fatalf("verify: %v", err)
	}

	if srv.verified != "c1" || !strings.Contains(out.String(), "provider said no") {
		t.Errorf("verified=%q out=%s", srv.verified, out.String())
	}
}
