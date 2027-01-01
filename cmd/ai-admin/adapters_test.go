package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/ai"
)

type fakeOrgPlatform struct {
	organizationv1.OrganizationPlatformAdminServiceClient
	resp *organizationv1.CheckMembershipResponse
	err  error
}

func (f fakeOrgPlatform) CheckMembership(context.Context, *organizationv1.CheckMembershipRequest, ...grpc.CallOption) (*organizationv1.CheckMembershipResponse, error) {
	return f.resp, f.err
}

func TestOrganizationRoles_ReturnsTheRoleOnlyForMembers(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		resp *organizationv1.CheckMembershipResponse
		want string
	}{
		{"owner", &organizationv1.CheckMembershipResponse{IsMember: true, Role: "owner"}, "owner"},
		{"member", &organizationv1.CheckMembershipResponse{IsMember: true, Role: "member"}, "member"},
		{"non-member with a stray role", &organizationv1.CheckMembershipResponse{IsMember: false, Role: "owner"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := organizationRoles{client: fakeOrgPlatform{resp: tc.resp}}.OrganizationRole(ctx, "o", "p")
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestOrganizationRoles_PropagatesLookupFailure(t *testing.T) {
	_, err := organizationRoles{client: fakeOrgPlatform{err: errors.New("down")}}.OrganizationRole(context.Background(), "o", "p")
	require.Error(t, err)
}

type fakePurgeStore struct {
	row        airepo.Credential
	getErr     error
	deleteErr  error
	deletedIDs []string
}

func (f *fakePurgeStore) GetByScope(_ context.Context, scope, scopeID string) (airepo.Credential, error) {
	if scope != airepo.ScopeProject {
		return airepo.Credential{}, errors.New("wrong scope")
	}
	return f.row, f.getErr
}

func (f *fakePurgeStore) Delete(_ context.Context, id string) error {
	f.deletedIDs = append(f.deletedIDs, id)
	return f.deleteErr
}

func TestProjectPurger_DeletesTheProjectsCredential(t *testing.T) {
	store := &fakePurgeStore{row: airepo.Credential{ID: "c1"}}

	err := projectPurger{store: store}.PurgeProject(context.Background(), "p1")

	require.NoError(t, err)
	require.Equal(t, []string{"c1"}, store.deletedIDs)
}

func TestProjectPurger_IsIdempotent(t *testing.T) {
	t.Run("no credential", func(t *testing.T) {
		store := &fakePurgeStore{getErr: airepo.ErrNotFound}
		require.NoError(t, projectPurger{store: store}.PurgeProject(context.Background(), "p1"))
		require.Empty(t, store.deletedIDs)
	})
	t.Run("deleted concurrently", func(t *testing.T) {
		store := &fakePurgeStore{row: airepo.Credential{ID: "c1"}, deleteErr: airepo.ErrNotFound}
		require.NoError(t, projectPurger{store: store}.PurgeProject(context.Background(), "p1"))
	})
}

func TestProjectPurger_ReportsStoreFailures(t *testing.T) {
	require.Error(t, projectPurger{store: &fakePurgeStore{getErr: errors.New("db")}}.PurgeProject(context.Background(), "p1"))
	require.Error(t, projectPurger{store: &fakePurgeStore{row: airepo.Credential{ID: "c"}, deleteErr: errors.New("db")}}.PurgeProject(context.Background(), "p1"))
}

func TestLLMVerifier_ProbesProviderAndReportsFailures(t *testing.T) {
	var gotAuth string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"p"},"finish_reason":"length"}]}`)
	}))
	defer srv.Close()
	target := ai.VerifyTarget{Provider: airepo.ProviderOpenAICompatible, BaseURL: srv.URL, APIKey: "sk-x", Model: "m"}

	require.NoError(t, llmVerifier{allowInsecure: true}.Verify(context.Background(), target))
	require.Equal(t, "Bearer sk-x", gotAuth)

	status = http.StatusUnauthorized
	require.Error(t, llmVerifier{allowInsecure: true}.Verify(context.Background(), target))
}

func TestLLMVerifier_RefusesLoopbackWithoutDevException(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("loopback endpoint was contacted")
	}))
	defer srv.Close()

	err := llmVerifier{}.Verify(context.Background(), ai.VerifyTarget{Provider: airepo.ProviderOpenAICompatible, BaseURL: srv.URL, APIKey: "k", Model: "m"})

	require.ErrorIs(t, err, llm.ErrBlockedAddress)
}

func TestLLMVerifier_RejectsUnknownProvider(t *testing.T) {
	require.Error(t, llmVerifier{}.Verify(context.Background(), ai.VerifyTarget{Provider: "bogus", APIKey: "k"}))
}
