package routing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/routingrepo"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/routing"
)

type fakePlatformOps struct {
	view    routing.DomainView
	views   []routing.DomainView
	blocked []routingrepo.BlockedHostname
	next    string
	err     error

	calls      int
	gotList    routing.PlatformListInput
	gotID      string
	gotReason  string
	gotHost    string
	gotPageTok string
}

func (f *fakePlatformOps) ListAllCustomDomains(_ context.Context, in routing.PlatformListInput) ([]routing.DomainView, string, error) {
	f.calls++
	f.gotList = in
	return f.views, f.next, f.err
}

func (f *fakePlatformOps) ForceReleaseCustomDomain(_ context.Context, id, reason string) (routing.DomainView, error) {
	f.calls++
	f.gotID, f.gotReason = id, reason
	return f.view, f.err
}

func (f *fakePlatformOps) BlockHostname(_ context.Context, hostname, reason string) (routingrepo.BlockedHostname, error) {
	f.calls++
	f.gotHost, f.gotReason = hostname, reason
	return routingrepo.BlockedHostname{Hostname: hostname, Reason: reason, CreatedAt: time.Unix(5000, 0)}, f.err
}

func (f *fakePlatformOps) UnblockHostname(_ context.Context, hostname string) error {
	f.calls++
	f.gotHost = hostname
	return f.err
}

func (f *fakePlatformOps) ListBlockedHostnames(_ context.Context, _ int, pageToken string) ([]routingrepo.BlockedHostname, string, error) {
	f.calls++
	f.gotPageTok = pageToken
	return f.blocked, f.next, f.err
}

func platformReq[T any](msg *T, trusted bool) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")
	if trusted {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceName, "operator-console")
	}
	return req
}

func TestPlatformServer_EveryRPCRejectsCallersThatAreNotTrustedSystemServices(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(*routing.PlatformServer, bool) error{
		"ListAllCustomDomains": func(s *routing.PlatformServer, trusted bool) error {
			_, err := s.ListAllCustomDomains(connecttest.WithRequest(t, ctx, platformReq(&routingv1.ListAllCustomDomainsRequest{}, trusted)))
			return err
		},
		"ForceReleaseCustomDomain": func(s *routing.PlatformServer, trusted bool) error {
			_, err := s.ForceReleaseCustomDomain(connecttest.WithRequest(t, ctx, platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "abuse"}, trusted)))
			return err
		},
		"BlockHostname": func(s *routing.PlatformServer, trusted bool) error {
			_, err := s.BlockHostname(connecttest.WithRequest(t, ctx, platformReq(&routingv1.BlockHostnameRequest{Hostname: "evil.example.com", Reason: "abuse"}, trusted)))
			return err
		},
		"UnblockHostname": func(s *routing.PlatformServer, trusted bool) error {
			_, err := s.UnblockHostname(connecttest.WithRequest(t, ctx, platformReq(&routingv1.UnblockHostnameRequest{Hostname: "evil.example.com"}, trusted)))
			return err
		},
		"ListBlockedHostnames": func(s *routing.PlatformServer, trusted bool) error {
			_, err := s.ListBlockedHostnames(connecttest.WithRequest(t, ctx, platformReq(&routingv1.ListBlockedHostnamesRequest{}, trusted)))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ops := &fakePlatformOps{}
			srv := routing.NewPlatformServer(ops)

			// Act
			err := call(srv, false)

			// Assert
			require.Error(t, err)
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls, "a tenant credential must never reach the service")

			// ...and the trusted caller is admitted.
			require.NoError(t, call(srv, true))
			require.Equal(t, 1, ops.calls)
		})
	}
}

func TestPlatformServer_ListAll_ForwardsFiltersAndReturnsDomains(t *testing.T) {
	// Arrange
	ops := &fakePlatformOps{views: []routing.DomainView{sampleView()}, next: "tok"}
	srv := routing.NewPlatformServer(ops)

	// Act
	resp, err := srv.ListAllCustomDomains(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ListAllCustomDomainsRequest{
		Hostname: "www.example.com", ProjectId: testProject,
		State: "RELEASED", PageSize: 7, PageToken: "p",
	}, true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, routing.PlatformListInput{
		Hostname: "www.example.com", ProjectID: testProject, State: routing.StateReleased, PageSize: 7, PageToken: "p",
	}, ops.gotList)
	require.Len(t, resp.GetCustomDomains(), 1)
	require.Equal(t, testDomain, resp.GetCustomDomains()[0].GetCustomDomainId())
	require.Equal(t, "tok", resp.GetNextPageToken())
}

func TestPlatformServer_ForceRelease_ForwardsTheReasonAndMapsErrors(t *testing.T) {
	tests := map[string]struct {
		err  error
		want connect.Code
	}{
		"not found":        {routing.ErrDomainNotFound, connect.CodeNotFound},
		"missing reason":   {routing.ErrInvalidArgument, connect.CodeInvalidArgument},
		"unexpected error": {errors.New("db down"), connect.CodeInternal},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := routing.NewPlatformServer(&fakePlatformOps{err: tc.err})

			// Act
			_, err := srv.ForceReleaseCustomDomain(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "abuse"}, true)))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}

	// Arrange
	ops := &fakePlatformOps{view: sampleView()}

	// Act
	resp, err := routing.NewPlatformServer(ops).ForceReleaseCustomDomain(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "phishing"}, true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testDomain, ops.gotID)
	require.Equal(t, "phishing", ops.gotReason)
	require.Equal(t, testDomain, resp.GetCustomDomainId())
}

func TestPlatformServer_BlockUnblockAndList(t *testing.T) {
	// Arrange
	ops := &fakePlatformOps{blocked: []routingrepo.BlockedHostname{{Hostname: "evil.example.com", Reason: "x", CreatedAt: time.Unix(5000, 0)}}}
	srv := routing.NewPlatformServer(ops)
	ctx := context.Background()

	// Act
	blocked, blockErr := srv.BlockHostname(connecttest.WithRequest(t, ctx, platformReq(&routingv1.BlockHostnameRequest{Hostname: "evil.example.com", Reason: "phishing"}, true)))
	_, unblockErr := srv.UnblockHostname(connecttest.WithRequest(t, ctx, platformReq(&routingv1.UnblockHostnameRequest{Hostname: "evil.example.com"}, true)))
	list, listErr := srv.ListBlockedHostnames(connecttest.WithRequest(t, ctx, platformReq(&routingv1.ListBlockedHostnamesRequest{PageToken: "a"}, true)))

	// Assert
	require.NoError(t, blockErr)
	require.NoError(t, unblockErr)
	require.NoError(t, listErr)
	require.Equal(t, "phishing", blocked.GetReason())
	require.Equal(t, int64(5000), blocked.GetCreateTime().GetSeconds())
	require.Equal(t, "a", ops.gotPageTok)
	require.Len(t, list.GetBlockedHostnames(), 1)
}

func TestPlatformServer_BlockHostname_MapsAnInvalidHostnameToInvalidArgument(t *testing.T) {
	// Arrange
	srv := routing.NewPlatformServer(&fakePlatformOps{err: routing.ErrInvalidHostname})

	// Act
	_, err := srv.BlockHostname(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.BlockHostnameRequest{Hostname: "*.x", Reason: "r"}, true)))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func operatorReq[T any](msg *T, isOperator bool) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	if isOperator {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	}
	return req
}

func TestPlatformServer_AdmitsPlatformOperatorUsersButRejectsTenantUsers(t *testing.T) {
	// Arrange
	ctx := context.Background()
	ops := &fakePlatformOps{}
	srv := routing.NewPlatformServer(ops)

	// Act
	_, tenantErr := srv.ListAllCustomDomains(connecttest.WithRequest(t, ctx, operatorReq(&routingv1.ListAllCustomDomainsRequest{}, false)))
	_, operatorErr := srv.ListAllCustomDomains(connecttest.WithRequest(t, ctx, operatorReq(&routingv1.ListAllCustomDomainsRequest{}, true)))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(tenantErr))
	require.NoError(t, operatorErr)
	require.Equal(t, 1, ops.calls)
}
