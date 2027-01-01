package pubsub_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsubrepo"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/pubsub"
)

type fakePlatformOps struct {
	accounts []pubsubrepo.Account
	next     string
	err      error

	calls     int
	gotList   pubsub.PlatformListInput
	gotID     string
	gotReason string
}

func (f *fakePlatformOps) ListAllAccounts(_ context.Context, in pubsub.PlatformListInput) ([]pubsubrepo.Account, string, error) {
	f.calls++
	f.gotList = in
	return f.accounts, f.next, f.err
}

func (f *fakePlatformOps) SuspendAccount(_ context.Context, projectID, reason string) (pubsubrepo.Account, error) {
	f.calls++
	f.gotID, f.gotReason = projectID, reason
	return pubsubrepo.Account{ProjectID: projectID, State: "ACTIVE"}, f.err
}

func (f *fakePlatformOps) ResumeAccount(_ context.Context, projectID string) (pubsubrepo.Account, error) {
	f.calls++
	f.gotID = projectID
	return pubsubrepo.Account{ProjectID: projectID, State: "ACTIVE"}, f.err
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
	project := uuid.New().String()
	calls := map[string]func(*pubsub.PlatformServer, bool) error{
		"ListAllAccounts": func(s *pubsub.PlatformServer, trusted bool) error {
			_, err := s.ListAllAccounts(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.ListAllAccountsRequest{}, trusted)))
			return err
		},
		"SuspendAccount": func(s *pubsub.PlatformServer, trusted bool) error {
			_, err := s.SuspendAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: project, Reason: "abuse"}, trusted)))
			return err
		},
		"ResumeAccount": func(s *pubsub.PlatformServer, trusted bool) error {
			_, err := s.ResumeAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.ResumeAccountRequest{ProjectId: project}, trusted)))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ops := &fakePlatformOps{}
			srv := pubsub.NewPlatformServer(ops)

			// Act
			err := call(srv, false)

			// Assert
			require.Error(t, err)
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls, "a tenant credential must never reach the service")
			require.NoError(t, call(srv, true))
			require.Equal(t, 1, ops.calls)
		})
	}
}

func TestPlatformServer_ListAllAccounts_ForwardsFiltersAndRendersSuspension(t *testing.T) {
	// Arrange
	project := uuid.New().String()
	at := time.Unix(1700000000, 0)
	ops := &fakePlatformOps{
		accounts: []pubsubrepo.Account{{ProjectID: project, State: "ACTIVE", SuspendedAt: &at, SuspendReason: "abuse"}},
		next:     "tok",
	}
	srv := pubsub.NewPlatformServer(ops)

	// Act
	resp, err := srv.ListAllAccounts(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.ListAllAccountsRequest{
		ProjectId: project, SuspendedOnly: true, PageSize: 7, PageToken: "p",
	}, true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, pubsub.PlatformListInput{ProjectID: project, SuspendedOnly: true, PageSize: 7, PageToken: "p"}, ops.gotList)
	require.Len(t, resp.GetAccounts(), 1)
	got := resp.GetAccounts()[0]
	require.True(t, got.GetSuspended())
	require.Equal(t, "abuse", got.GetSuspendReason())
	require.Equal(t, at.Unix(), got.GetSuspendTime().AsTime().Unix())
	require.Equal(t, "tok", resp.GetNextPageToken())
}

func TestPlatformServer_Suspend_MapsServiceErrors(t *testing.T) {
	tests := map[string]struct {
		err  error
		code connect.Code
	}{
		"unknown project":  {pubsub.ErrNotFound, connect.CodeNotFound},
		"missing reason":   {pubsub.ErrInvalidArgument, connect.CodeInvalidArgument},
		"unexpected error": {errors.New("boom"), connect.CodeInternal},
		// A timeout means the backend could not be reached, not a service bug.
		"backend timeout": {context.DeadlineExceeded, connect.CodeUnavailable},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			srv := pubsub.NewPlatformServer(&fakePlatformOps{err: tc.err})

			_, err := srv.SuspendAccount(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: uuid.New().String(), Reason: "r"}, true)))

			require.Equal(t, tc.code, connect.CodeOf(err))
		})
	}
}

func operatorReq[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func TestPlatformServer_ListAllAccounts_AdmitsAnOperatorButSuspendAndResumeDoNot(t *testing.T) {
	// Arrange: the read-only list is open to an Operator (ADR-0127); the
	// operations that change an account stay with the trusted service.
	ctx := context.Background()
	project := uuid.New().String()
	ops := &fakePlatformOps{}
	srv := pubsub.NewPlatformServer(ops)

	// Act
	_, listErr := srv.ListAllAccounts(connecttest.WithRequest(t, ctx, operatorReq(&pubsubv1.ListAllAccountsRequest{})))
	callsAfterList := ops.calls
	_, suspendErr := srv.SuspendAccount(connecttest.WithRequest(t, ctx, operatorReq(&pubsubv1.SuspendAccountRequest{ProjectId: project, Reason: "abuse"})))
	_, resumeErr := srv.ResumeAccount(connecttest.WithRequest(t, ctx, operatorReq(&pubsubv1.ResumeAccountRequest{ProjectId: project})))

	// Assert
	require.NoError(t, listErr)
	require.Equal(t, 1, callsAfterList)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(suspendErr))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(resumeErr))
	require.Equal(t, 1, ops.calls, "an Operator must not reach SuspendAccount/ResumeAccount")
}
