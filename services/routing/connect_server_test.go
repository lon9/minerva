package routing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecterr"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/routing"
)

const (
	testProject = "11111111-1111-1111-1111-111111111111"
	testEnv     = "22222222-2222-2222-2222-222222222222"
	testApp     = "app-aaaaaaaaaa"
	testDomain  = "33333333-3333-3333-3333-333333333333"
)

// fakeDomainOps records the calls the Connect handler forwards.
type fakeDomainOps struct {
	view routing.DomainView
	list []routing.DomainView
	next string
	err  error

	calls     int
	gotCreate routing.CreateInput
	gotLabels map[string]string
	gotEtag   string
	gotList   routing.ListInput
	gotID     string
	gotProj   string
}

func (f *fakeDomainOps) CreateCustomDomain(_ context.Context, in routing.CreateInput) (routing.DomainView, error) {
	f.calls++
	f.gotCreate = in
	return f.view, f.err
}

func (f *fakeDomainOps) GetCustomDomain(_ context.Context, projectID, domainID string) (routing.DomainView, error) {
	f.calls++
	f.gotProj, f.gotID = projectID, domainID
	return f.view, f.err
}

func (f *fakeDomainOps) ListCustomDomains(_ context.Context, in routing.ListInput) ([]routing.DomainView, string, error) {
	f.calls++
	f.gotList = in
	return f.list, f.next, f.err
}

func (f *fakeDomainOps) GetLimits(_ context.Context, projectID string) ([]routing.ResourceLimit, error) {
	f.calls++
	f.gotProj = projectID
	return []routing.ResourceLimit{{Resource: "custom_domains", Limit: 20, Used: 4}}, f.err
}

func (f *fakeDomainOps) VerifyCustomDomain(_ context.Context, projectID, domainID string) (routing.DomainView, error) {
	f.calls++
	f.gotProj, f.gotID = projectID, domainID
	return f.view, f.err
}

func (f *fakeDomainOps) UpdateCustomDomainLabels(_ context.Context, projectID, domainID string, labels map[string]string, tag string) (routing.DomainView, error) {
	f.calls++
	f.gotProj, f.gotID, f.gotLabels, f.gotEtag = projectID, domainID, labels, tag
	return f.view, f.err
}

func (f *fakeDomainOps) DeleteCustomDomain(_ context.Context, projectID, domainID string) (routing.DomainView, error) {
	f.calls++
	f.gotProj, f.gotID = projectID, domainID
	return f.view, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleView() routing.DomainView {
	notAfter := time.Unix(9000, 0)
	verified := time.Unix(8000, 0)
	return routing.DomainView{
		ID: testDomain, ProjectID: testProject, EnvironmentID: testEnv, Target: routing.Target{Kind: "Application", ID: testApp},
		Hostname: "www.example.com", State: routing.StateActive,
		DNSRecords: []routing.DNSRecord{
			{Type: "TXT", Name: "_minerva-challenge.www.example.com", Value: "minerva-verification=tok"},
			{Type: "CNAME", Name: "www.example.com", Value: "web-abc.apps.example.test"},
		},
		LastCheck:           &routing.DomainCheck{TXTOK: true, TargetOK: true, CAAWarning: true, CheckedAt: time.Unix(7500, 0)},
		CertificateNotAfter: &notAfter,
		CreatedAt:           time.Unix(7000, 0),
		VerifiedAt:          &verified,
	}
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*routing.Server) error
	}{
		{"CreateCustomDomain", "routing.customdomains.create", func(s *routing.Server) error {
			_, err := s.CreateCustomDomain(connecttest.WithRequest(t, ctx, withCaller(&routingv1.CreateCustomDomainRequest{ProjectId: testProject, Hostname: "www.example.com"})))
			return err
		}},
		{"GetCustomDomain", "routing.customdomains.read", func(s *routing.Server) error {
			_, err := s.GetCustomDomain(connecttest.WithRequest(t, ctx, withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))
			return err
		}},
		{"ListCustomDomains", "routing.customdomains.read", func(s *routing.Server) error {
			_, err := s.ListCustomDomains(connecttest.WithRequest(t, ctx, withCaller(&routingv1.ListCustomDomainsRequest{ProjectId: testProject})))
			return err
		}},
		{"GetLimits", "routing.customdomains.read", func(s *routing.Server) error {
			_, err := s.GetLimits(connecttest.WithRequest(t, ctx, withCaller(&routingv1.GetLimitsRequest{ProjectId: testProject})))
			return err
		}},
		{"VerifyCustomDomain", "routing.customdomains.create", func(s *routing.Server) error {
			_, err := s.VerifyCustomDomain(connecttest.WithRequest(t, ctx, withCaller(&routingv1.VerifyCustomDomainRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateCustomDomain", "routing.customdomains.update", func(s *routing.Server) error {
			_, err := s.UpdateCustomDomain(connecttest.WithRequest(t, ctx, withCaller(&routingv1.UpdateCustomDomainRequest{ProjectId: testProject})))
			return err
		}},
		{"DeleteCustomDomain", "routing.customdomains.delete", func(s *routing.Server) error {
			_, err := s.DeleteCustomDomain(connecttest.WithRequest(t, ctx, withCaller(&routingv1.DeleteCustomDomainRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeDomainOps{view: sampleView()}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(routing.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{view: sampleView()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	// Act
	_, err := routing.NewServer(ops, authz).GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_RejectsRequestsWithoutAnIdentifiableCaller(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), &routingv1.GetCustomDomainRequest{ProjectId: testProject}))

	// Assert
	require.Error(t, err)
	require.Zero(t, ops.calls)
}

func TestServer_CreateCustomDomain_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.CreateCustomDomainRequest{
		ProjectId: testProject, EnvironmentId: testEnv, Target: &routingv1.CreateCustomDomainRequest_ApplicationId{ApplicationId: testApp}, Hostname: "WWW.Example.com",
	})))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, routing.CreateInput{ProjectID: testProject, EnvironmentID: testEnv, Target: routing.Target{Kind: "Application", ID: testApp}, Hostname: "WWW.Example.com"}, ops.gotCreate)
	// Assert: response side
	got := resp
	require.Equal(t, testDomain, got.GetCustomDomainId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnv, got.GetEnvironmentId())
	require.Equal(t, testApp, got.GetApplicationId())
	require.Equal(t, "www.example.com", got.GetHostname())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, got.GetStatus().GetPhase())
	require.Len(t, got.GetDnsRecords(), 2)
	require.Equal(t, "TXT", got.GetDnsRecords()[0].GetType())
	require.Equal(t, "minerva-verification=tok", got.GetDnsRecords()[0].GetValue())
	require.True(t, got.GetLastCheck().GetTxtOk())
	require.True(t, got.GetLastCheck().GetTargetOk())
	require.True(t, got.GetLastCheck().GetCaaWarning())
	require.Equal(t, int64(7500), got.GetLastCheck().GetCheckTime().GetSeconds())
	require.Equal(t, int64(9000), got.GetCertificateExpireTime().GetSeconds())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
	require.Equal(t, int64(8000), got.GetVerifyTime().GetSeconds())
}

func TestServer_Response_OmitsOptionalFieldsBeforeTheyExist(t *testing.T) {
	// Arrange
	view := sampleView()
	view.State = routing.StatePendingDNS
	view.LastCheck, view.CertificateNotAfter, view.VerifiedAt = nil, nil, nil
	s := routing.NewServer(&fakeDomainOps{view: view}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject, CustomDomainId: testDomain})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Equal(t, "PendingDNS", resp.GetStatus().GetReason())
	require.Nil(t, resp.GetLastCheck())
	require.Nil(t, resp.GetCertificateExpireTime())
	require.Nil(t, resp.GetVerifyTime())
}

func TestServer_StateMapsEveryLifecycleState(t *testing.T) {
	type want struct {
		phase  commonv1.ResourcePhase
		reason string
	}
	cases := map[routing.State]want{
		routing.StatePendingDNS:       {commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "PendingDNS"},
		routing.StateProvisioning:     {commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Provisioning"},
		routing.StateActive:           {commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active"},
		routing.StateDNSMisconfigured: {commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "DNSMisconfigured"},
		routing.StateFailed:           {commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Failed"},
		routing.StateExpired:          {commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Expired"},
		routing.StateReleased:         {commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Released"},
		routing.StateDeleting:         {commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting"},
	}
	for state, w := range cases {
		t.Run(string(state), func(t *testing.T) {
			// Arrange
			view := sampleView()
			view.State = state
			view.FailureReason = "boom"
			s := routing.NewServer(&fakeDomainOps{view: view}, authztest.NewAllowAllPermissionChecker())

			// Act
			resp, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, w.phase, resp.GetStatus().GetPhase())
			require.Equal(t, w.reason, resp.GetStatus().GetReason())
			require.Equal(t, "boom", resp.GetStatus().GetMessage())
		})
	}
}

func TestServer_ListCustomDomains_TranslatesFilterPagingAndItems(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{list: []routing.DomainView{sampleView(), sampleView()}, next: "tok2"}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListCustomDomains(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.ListCustomDomainsRequest{
		ProjectId: testProject, EnvironmentId: testEnv, ApplicationId: testApp, PageSize: 25, PageToken: "tok1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, routing.ListInput{ProjectID: testProject, EnvironmentID: testEnv, Target: routing.Target{Kind: "Application", ID: testApp}, PageSize: 25, PageToken: "tok1"}, ops.gotList)
	require.Len(t, resp.GetCustomDomains(), 2)
	require.Equal(t, "tok2", resp.GetNextPageToken())
}

func TestServer_ListCustomDomains_ForwardsTheHostnameFilter(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ListCustomDomains(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.ListCustomDomainsRequest{
		ProjectId: testProject, Hostname: "www.example.com",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "www.example.com", ops.gotList.Hostname)
}

func TestServer_VerifyAndDelete_ForwardTheProjectAndDomain(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{view: sampleView()}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, verifyErr := s.VerifyCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.VerifyCustomDomainRequest{ProjectId: testProject, CustomDomainId: testDomain})))
	verifyProj, verifyID := ops.gotProj, ops.gotID
	_, deleteErr := s.DeleteCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.DeleteCustomDomainRequest{ProjectId: testProject, CustomDomainId: "other"})))

	// Assert
	require.NoError(t, verifyErr)
	require.NoError(t, deleteErr)
	require.Equal(t, testProject, verifyProj)
	require.Equal(t, testDomain, verifyID)
	require.Equal(t, "other", ops.gotID)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"domain not found", routing.ErrDomainNotFound, connect.CodeNotFound},
		{"target not found", routing.ErrTargetNotFound, connect.CodeNotFound},
		{"invalid argument", routing.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"invalid hostname", routing.ErrInvalidHostname, connect.CodeInvalidArgument},
		{"hostname blocked", routing.ErrHostnameBlocked, connect.CodeInvalidArgument},
		{"not a web application", routing.ErrNotWebApplication, connect.CodeFailedPrecondition},
		{"limit exceeded", routing.ErrLimitExceeded, connect.CodeResourceExhausted},
		{"rate limited", routing.ErrRateLimited, connect.CodeResourceExhausted},
		{"invalid state", routing.ErrInvalidState, connect.CodeFailedPrecondition},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := routing.NewServer(&fakeDomainOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_LimitExceededCarriesTheQuotaReason(t *testing.T) {
	// Arrange
	s := routing.NewServer(&fakeDomainOps{err: routing.ErrLimitExceeded}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connecterr.ReasonQuotaExceeded, connecterr.ReasonOf(err))
}

func TestServer_InternalErrorsDoNotLeakTheirText(t *testing.T) {
	// Arrange
	s := routing.NewServer(&fakeDomainOps{err: errors.New("pq: password authentication failed")}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject})))

	// Assert
	require.NotContains(t, err.Error(), "password")
}

func TestServer_CreateCustomDomain_ForAFunctionPassesAndReturnsItsKind(t *testing.T) {
	// Arrange
	view := sampleView()
	view.Target = routing.Target{Kind: "Function", ID: "fn-aaaaaaaaaa"}
	ops := &fakeDomainOps{view: view}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.CreateCustomDomainRequest{
		ProjectId: testProject, EnvironmentId: testEnv, Target: &routingv1.CreateCustomDomainRequest_FunctionId{FunctionId: "fn-aaaaaaaaaa"}, Hostname: "api.example.com",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, routing.Target{Kind: "Function", ID: "fn-aaaaaaaaaa"}, ops.gotCreate.Target)
	require.Equal(t, "fn-aaaaaaaaaa", resp.GetFunctionId())
	require.Empty(t, resp.GetApplicationId())
}

func TestServer_ListCustomDomains_FiltersByFunction(t *testing.T) {
	ops := &fakeDomainOps{}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.ListCustomDomains(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.ListCustomDomainsRequest{
		ProjectId: testProject, FunctionId: "fn-aaaaaaaaaa",
	})))

	require.NoError(t, err)
	require.Equal(t, routing.Target{Kind: "Function", ID: "fn-aaaaaaaaaa"}, ops.gotList.Target)
}

func TestServer_ListCustomDomains_RejectsBothTargetFilters(t *testing.T) {
	ops := &fakeDomainOps{}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.ListCustomDomains(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.ListCustomDomainsRequest{
		ProjectId: testProject, ApplicationId: testApp, FunctionId: "fn-aaaaaaaaaa",
	})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_GetLimits_ReturnsTheLimitsTheServiceReports(t *testing.T) {
	// Arrange
	ops := &fakeDomainOps{}
	s := routing.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetLimits(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetLimitsRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetLimits(), 1)
	require.Equal(t, "custom_domains", resp.GetLimits()[0].GetResource())
	require.Equal(t, int32(20), resp.GetLimits()[0].GetLimit())
	require.Equal(t, int32(4), resp.GetLimits()[0].GetUsed())
	require.Equal(t, testProject, ops.gotProj)
}
