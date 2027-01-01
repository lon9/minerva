package admin_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

type fakeProjectAgents struct {
	gotToken string
	agent    workloadidentity.ProjectAgent
	err      error
}

func (f *fakeProjectAgents) Resolve(_ context.Context, token string) (workloadidentity.ProjectAgent, error) {
	f.gotToken = token
	return f.agent, f.err
}

func newProjectAgentPlatformServer(agents *fakeProjectAgents) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, admin.WithPlatformProjectAgents(agents))
}

func TestPlatformServer_ResolveProjectAgent_ReturnsTheDerivedPrincipalToATrustedService(t *testing.T) {
	// Arrange
	agents := &fakeProjectAgents{agent: workloadidentity.ProjectAgent{ProjectID: "p1", ClusterID: "wl2", Namespace: "env-1", ServiceAccount: "app"}}
	s := newProjectAgentPlatformServer(agents)

	// Act
	resp, err := s.ResolveProjectAgent(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.ResolveProjectAgentRequest{Token: "tok"}, "sa-registry")))

	// Assert
	if err != nil {
		t.Fatalf("ResolveProjectAgent: %v", err)
	}
	got := resp
	if agents.gotToken != "tok" || got.GetPrincipal() != "project-agent:p1" || got.GetProjectId() != "p1" ||
		got.GetClusterId() != "wl2" || got.GetNamespace() != "env-1" || got.GetServiceAccount() != "app" {
		t.Fatalf("resp = %+v (token %q)", got, agents.gotToken)
	}
}

func TestPlatformServer_ResolveProjectAgent_DeniesCallersThatAreNotTrustedServices(t *testing.T) {
	cases := map[string]func(*iamv1.ResolveProjectAgentRequest) *iamv1.ResolveProjectAgentRequest{
		"operator": func(r *iamv1.ResolveProjectAgentRequest) *iamv1.ResolveProjectAgentRequest {
			return withOperatorCallerHeaders(r)
		},
		"tenant account": func(r *iamv1.ResolveProjectAgentRequest) *iamv1.ResolveProjectAgentRequest {
			return withServiceAccountCallerHeaders(r, "sa")
		},
		"non-operator user": func(r *iamv1.ResolveProjectAgentRequest) *iamv1.ResolveProjectAgentRequest {
			return withNonOperatorCallerHeaders(r)
		},
	}
	for name, as := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			agents := &fakeProjectAgents{}
			s := newProjectAgentPlatformServer(agents)

			// Act
			_, err := s.ResolveProjectAgent(connecttest.WithRequest(t, context.Background(), as(&iamv1.ResolveProjectAgentRequest{Token: "tok"})))

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("code = %v, want PermissionDenied", connect.CodeOf(err))
			}
			if agents.gotToken != "" {
				t.Fatal("token was verified for an unauthorised caller")
			}
		})
	}
}

func TestPlatformServer_ResolveProjectAgent_MapsFailures(t *testing.T) {
	cases := []struct {
		name  string
		token string
		err   error
		want  connect.Code
	}{
		{"empty token", "", nil, connect.CodeInvalidArgument},
		{"caller-attributable", "tok", fmt.Errorf("%w: bad", workloadidentity.ErrUnauthenticated), connect.CodeUnauthenticated},
		{"upstream", "tok", errors.New("project service down"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := newProjectAgentPlatformServer(&fakeProjectAgents{err: tc.err})

			// Act
			_, err := s.ResolveProjectAgent(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.ResolveProjectAgentRequest{Token: tc.token}, "sa-registry")))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err %v)", connect.CodeOf(err), tc.want, err)
			}
		})
	}
}

func TestPlatformServer_ResolveProjectAgent_IsUnimplementedWhenNotWired(t *testing.T) {
	// Arrange
	s := admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})

	// Act
	_, err := s.ResolveProjectAgent(connecttest.WithRequest(t, context.Background(), withTrustedServiceCallerHeaders(&iamv1.ResolveProjectAgentRequest{Token: "tok"}, "sa")))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}
