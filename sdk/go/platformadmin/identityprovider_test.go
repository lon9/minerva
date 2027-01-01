package platformadmin_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockIdentityProviderServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	create     func(context.Context, *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error)
	update     func(context.Context, *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error)
	setEnabled func(context.Context, *iamv1.SetIdentityProviderEnabledRequest) (*iamv1.IdentityProvider, error)
	del        func(context.Context, *iamv1.DeleteIdentityProviderRequest) (*iamv1.DeleteIdentityProviderResponse, error)
	list       func(context.Context, *iamv1.ListIdentityProvidersRequest) (*iamv1.ListIdentityProvidersResponse, error)
}

func (m *mockIdentityProviderServer) CreateIdentityProvider(ctx context.Context, req *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	return m.create(ctx, req)
}

func (m *mockIdentityProviderServer) UpdateIdentityProvider(ctx context.Context, req *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	return m.update(ctx, req)
}

func (m *mockIdentityProviderServer) SetIdentityProviderEnabled(ctx context.Context, req *iamv1.SetIdentityProviderEnabledRequest) (*iamv1.IdentityProvider, error) {
	return m.setEnabled(ctx, req)
}

func (m *mockIdentityProviderServer) DeleteIdentityProvider(ctx context.Context, req *iamv1.DeleteIdentityProviderRequest) (*iamv1.DeleteIdentityProviderResponse, error) {
	return m.del(ctx, req)
}

func (m *mockIdentityProviderServer) ListIdentityProviders(ctx context.Context, req *iamv1.ListIdentityProvidersRequest) (*iamv1.ListIdentityProvidersResponse, error) {
	return m.list(ctx, req)
}

func TestCreateIdentityProvider_SendsEveryField(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateIdentityProviderRequest
	mock := &mockIdentityProviderServer{
		create: func(_ context.Context, req *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
			gotReq = req
			return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId(), Source: "api"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.CreateIdentityProvider(context.Background(), &iamv1.CreateIdentityProviderRequest{
		IdentityProviderId: "corp", Type: "oidc", DisplayName: "Corp", Issuer: "https://idp.example",
		ClientId: "cid", ClientSecret: "s3cret", Scopes: []string{"openid"}, Enabled: true,
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateIdentityProvider: %v", err)
	}
	if got.GetIdentityProviderId() != "corp" {
		t.Errorf("Id = %q, want corp", got.GetIdentityProviderId())
	}
	if gotReq.GetClientSecret() != "s3cret" || gotReq.GetIssuer() != "https://idp.example" || !gotReq.GetEnabled() {
		t.Errorf("server received %+v, want secret/issuer/enabled forwarded", gotReq)
	}
}

func TestUpdateIdentityProvider_SendsRequest(t *testing.T) {
	// Arrange
	var gotReq *iamv1.UpdateIdentityProviderRequest
	mock := &mockIdentityProviderServer{
		update: func(_ context.Context, req *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
			gotReq = req
			return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId()}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.UpdateIdentityProvider(context.Background(), &iamv1.UpdateIdentityProviderRequest{IdentityProviderId: "corp", Resource: &iamv1.IdentityProvider{DisplayName: "New"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}}})

	// Assert
	if err != nil {
		t.Fatalf("UpdateIdentityProvider: %v", err)
	}
	if gotReq.GetIdentityProviderId() != "corp" || gotReq.GetResource().GetDisplayName() != "New" || gotReq.GetResource().GetClientSecret() != "" {
		t.Errorf("server received %+v", gotReq)
	}
}

func TestSetIdentityProviderEnabled_SendsIDAndFlag(t *testing.T) {
	// Arrange
	var gotReq *iamv1.SetIdentityProviderEnabledRequest
	mock := &mockIdentityProviderServer{
		setEnabled: func(_ context.Context, req *iamv1.SetIdentityProviderEnabledRequest) (*iamv1.IdentityProvider, error) {
			gotReq = req
			return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId(), Enabled: req.GetEnabled()}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.SetIdentityProviderEnabled(context.Background(), "corp", true)

	// Assert
	if err != nil {
		t.Fatalf("SetIdentityProviderEnabled: %v", err)
	}
	if gotReq.GetIdentityProviderId() != "corp" || !gotReq.GetEnabled() || !got.GetEnabled() {
		t.Errorf("req = %+v, got = %+v", gotReq, got)
	}
}

func TestDeleteIdentityProvider_SendsID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteIdentityProviderRequest
	mock := &mockIdentityProviderServer{
		del: func(_ context.Context, req *iamv1.DeleteIdentityProviderRequest) (*iamv1.DeleteIdentityProviderResponse, error) {
			gotReq = req
			return &iamv1.DeleteIdentityProviderResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteIdentityProvider(context.Background(), "corp")

	// Assert
	if err != nil {
		t.Fatalf("DeleteIdentityProvider: %v", err)
	}
	if gotReq.GetIdentityProviderId() != "corp" {
		t.Errorf("Id = %q, want corp", gotReq.GetIdentityProviderId())
	}
}

func TestListIdentityProviders_ReturnsAllProviders(t *testing.T) {
	// Arrange
	mock := &mockIdentityProviderServer{
		list: func(context.Context, *iamv1.ListIdentityProvidersRequest) (*iamv1.ListIdentityProvidersResponse, error) {
			return &iamv1.ListIdentityProvidersResponse{Providers: []*iamv1.IdentityProvider{{IdentityProviderId: "a"}, {IdentityProviderId: "b"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.ListIdentityProviders(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListIdentityProviders: %v", err)
	}
	if len(got) != 2 || got[0].GetIdentityProviderId() != "a" || got[1].GetIdentityProviderId() != "b" {
		t.Errorf("providers = %v, want [a b]", got)
	}
}
