package admin_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/connecttest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeAppliedServices struct{}

func (fakeAppliedServices) GetVersion(context.Context, string) (int64, bool, error) {
	return 4, true, nil
}

func TestPlatformServer_GetAppliedProjectServices_ReturnsTheAppliedVersionToATrustedService(t *testing.T) {
	s := admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, admin.WithPlatformAppliedServices(fakeAppliedServices{}))
	req := &iamv1.GetAppliedProjectServicesRequest{ProjectId: "0b7c2f0e-6f2b-4c55-9a0e-2b1f8f6f6a11"}

	resp, err := s.GetAppliedProjectServices(connecttest.WithRequest(t, context.Background(), trustedCaller(req)))

	if err != nil || !resp.GetFound() || resp.GetServicesVersion() != 4 {
		t.Fatalf("resp = %v, err = %v", resp, err)
	}
	if _, err := s.GetAppliedProjectServices(context.Background(), req); connect.CodeOf(err) == 0 {
		t.Fatal("an unauthenticated caller was answered")
	}
}
