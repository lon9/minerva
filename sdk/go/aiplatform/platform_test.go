package aiplatform_test

import (
	"context"
	"net"
	"slices"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/aiplatform"
)

type fakeOperator struct {
	aiv1.UnimplementedAiOperatorServiceServer
	created  *aiv1.CreateOperatorAiCredentialRequest
	updated  *aiv1.UpdateAiCredentialRequest
	deleted  string
	enabled  *aiv1.SetAiCredentialEnabledRequest
	verified string
}

func (f *fakeOperator) CreateOperatorAiCredential(_ context.Context, r *aiv1.CreateOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.created = r
	return &aiv1.AiCredential{AiCredentialId: "c1", Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR, ApiKeySet: true}, nil
}

func (f *fakeOperator) UpdateOperatorAiCredential(_ context.Context, r *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.updated = r
	return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId}, nil
}

func (f *fakeOperator) DeleteOperatorAiCredential(_ context.Context, r *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteOperatorAiCredentialResponse, error) {
	f.deleted = r.AiCredentialId
	return &aiv1.DeleteOperatorAiCredentialResponse{}, nil
}

func (f *fakeOperator) SetOperatorAiCredentialEnabled(_ context.Context, r *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	f.enabled = r
	return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId, Enabled: r.Enabled}, nil
}

func (f *fakeOperator) GetOperatorAiCredential(context.Context, *aiv1.GetOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	return &aiv1.AiCredential{AiCredentialId: "c1"}, nil
}

func (f *fakeOperator) VerifyOperatorAiCredential(_ context.Context, r *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	f.verified = r.AiCredentialId
	return &aiv1.AiCredential{AiCredentialId: r.AiCredentialId, LastError: "boom"}, nil
}

func newClient(t *testing.T, srv aiv1.AiOperatorServiceServer) *aiplatform.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	aiv1.RegisterAiOperatorServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return aiplatform.NewClient(conn)
}

func TestCreateCredential_SendsAllFields(t *testing.T) {
	srv := &fakeOperator{}
	c := newClient(t, srv)

	got, err := c.CreateCredential(context.Background(), aiplatform.CreateCredentialInput{
		Provider: aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseURL: "https://llm.example", APIKey: "k", FastModel: "f", SmartModel: "s",
	})

	if err != nil {
		t.Fatalf("CreateCredential: %v", err)
	}
	if got.AiCredentialId != "c1" {
		t.Errorf("Id = %q", got.AiCredentialId)
	}
	r := srv.created
	if r.Provider != aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE || r.BaseUrl != "https://llm.example" || r.ApiKey != "k" || r.FastModel != "f" || r.SmartModel != "s" {
		t.Errorf("request = %v", r)
	}
}

func TestUpdateDeleteEnableVerifyGet(t *testing.T) {
	srv := &fakeOperator{}
	c := newClient(t, srv)
	ctx := context.Background()

	if _, err := c.UpdateCredential(ctx, aiplatform.UpdateCredentialInput{ID: "c1", FastModel: "f", SmartModel: "s"}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if srv.updated.AiCredentialId != "c1" || srv.updated.Resource.ApiKey != "" || srv.updated.Resource.FastModel != "f" || slices.Contains(srv.updated.UpdateMask.Paths, "api_key") {
		t.Errorf("updated = %v", srv.updated)
	}
	if err := c.DeleteCredential(ctx, "c1"); err != nil || srv.deleted != "c1" {
		t.Errorf("Delete: err=%v deleted=%q", err, srv.deleted)
	}
	if got, err := c.SetCredentialEnabled(ctx, "c1", true); err != nil || !got.Enabled || !srv.enabled.Enabled {
		t.Errorf("SetEnabled: %v %v", got, err)
	}
	if got, err := c.VerifyCredential(ctx, "c1"); err != nil || got.LastError != "boom" || srv.verified != "c1" {
		t.Errorf("Verify: %v %v", got, err)
	}
	if got, err := c.GetCredential(ctx); err != nil || got.AiCredentialId != "c1" {
		t.Errorf("Get: %v %v", got, err)
	}
}
