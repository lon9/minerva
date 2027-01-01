package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeUserDeactivator struct {
	calls []string // "<id>:<bool>"
	err   error
}

func (f *fakeUserDeactivator) SetDeactivated(_ context.Context, id string, deactivated bool) error {
	f.calls = append(f.calls, id+":"+map[bool]string{true: "true", false: "false"}[deactivated])
	return f.err
}

type fakeSessionRevoker struct {
	subjects []string
	err      error
}

func (f *fakeSessionRevoker) RevokeUserSessions(_ context.Context, subject string) error {
	f.subjects = append(f.subjects, subject)
	return f.err
}

func deactivationServer(d *fakeUserDeactivator, r *fakeSessionRevoker) *admin.PlatformServer {
	return newPlatformScopeFixture().server(admin.WithPlatformUserDeactivation(d, r))
}

func TestPlatformServer_DeactivateUser_marksTheUserAndRevokesItsHydraSessions(t *testing.T) {
	// Arrange
	d, r := &fakeUserDeactivator{}, &fakeSessionRevoker{}
	s := deactivationServer(d, r)

	// Act
	_, err := s.DeactivateUser(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.DeactivateUserRequest{UserId: "user-2"})))

	// Assert
	if err != nil {
		t.Fatalf("DeactivateUser: %v", err)
	}
	if len(d.calls) != 1 || d.calls[0] != "user-2:true" {
		t.Fatalf("SetDeactivated calls = %v", d.calls)
	}
	if len(r.subjects) != 1 || r.subjects[0] != "user-2" {
		t.Fatalf("revoked subjects = %v", r.subjects)
	}
}

func TestPlatformServer_DeactivateUser_refusesNonOperatorsAndSelf(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		req  *iamv1.DeactivateUserRequest
		code connect.Code
	}{
		{"non operator", withNonOperatorCallerHeaders(&iamv1.DeactivateUserRequest{UserId: "user-2"}), connect.CodePermissionDenied},
		{"self", withOperatorCallerHeaders(&iamv1.DeactivateUserRequest{UserId: "operator-1"}), connect.CodeFailedPrecondition},
		{"empty id", withOperatorCallerHeaders(&iamv1.DeactivateUserRequest{}), connect.CodeInvalidArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, r := &fakeUserDeactivator{}, &fakeSessionRevoker{}
			_, err := deactivationServer(d, r).DeactivateUser(connecttest.WithRequest(t, ctx, tc.req))
			if connect.CodeOf(err) != tc.code {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, tc.code)
			}
			if len(d.calls) != 0 || len(r.subjects) != 0 {
				t.Fatalf("a refused call changed state: %v %v", d.calls, r.subjects)
			}
		})
	}
}

func TestPlatformServer_DeactivateUser_unknownUserIsNotFoundAndRevocationFailureIsReported(t *testing.T) {
	ctx := context.Background()
	req := func() *iamv1.DeactivateUserRequest {
		return withOperatorCallerHeaders(&iamv1.DeactivateUserRequest{UserId: "user-2"})
	}

	_, err := deactivationServer(&fakeUserDeactivator{err: repo.ErrNotFound}, &fakeSessionRevoker{}).DeactivateUser(connecttest.WithRequest(t, ctx, req()))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown user: code = %v (%v), want NotFound", connect.CodeOf(err), err)
	}

	// The flag is already set when the revocation fails, so the call fails
	// (the Operator retries; both steps are idempotent).
	d := &fakeUserDeactivator{}
	_, err = deactivationServer(d, &fakeSessionRevoker{err: errors.New("hydra down")}).DeactivateUser(connecttest.WithRequest(t, ctx, req()))
	if err == nil || connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("revocation failure: err = %v, want Unavailable", err)
	}
	if len(d.calls) != 1 {
		t.Fatalf("the flag must be set before the revocation is attempted: %v", d.calls)
	}
}

func TestPlatformServer_ReactivateUser_clearsTheFlag(t *testing.T) {
	d, r := &fakeUserDeactivator{}, &fakeSessionRevoker{}
	_, err := deactivationServer(d, r).ReactivateUser(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ReactivateUserRequest{UserId: "user-2"})))
	if err != nil {
		t.Fatalf("ReactivateUser: %v", err)
	}
	if len(d.calls) != 1 || d.calls[0] != "user-2:false" {
		t.Fatalf("calls = %v", d.calls)
	}
}

func TestPlatformServer_DeactivateUser_withoutTheOptionIsUnimplemented(t *testing.T) {
	s := newPlatformScopeFixture().server()
	_, err := s.DeactivateUser(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.DeactivateUserRequest{UserId: "user-2"})))
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}
