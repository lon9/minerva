package users_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/users"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeUsers struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
}

func (fakeUsers) ListAllUsers(_ context.Context, _ *iamv1.ListAllUsersRequest) (*iamv1.ListUsersResponse, error) {
	return &iamv1.ListUsersResponse{Users: []*iamv1.User{
		{UserId: "user-1", Email: "a@example.test"},
		{UserId: "user-2", Email: "b@example.test"},
	}}, nil
}

func TestList_PrintsUsersFromEveryOrganization(t *testing.T) {
	// Arrange
	f, stdout := optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, fakeUsers{})
	})

	// Act
	err := clitest.Exec(t, optest.NewRootCmd(users.NewCommand(f)), stdout, "users", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "user-1") || !strings.Contains(out, "b@example.test") {
		t.Errorf("output %q, want both users", out)
	}
}

type fakeDeactivation struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	deactivated, reactivated []string
}

func (f *fakeDeactivation) DeactivateUser(_ context.Context, r *iamv1.DeactivateUserRequest) (*iamv1.DeactivateUserResponse, error) {
	f.deactivated = append(f.deactivated, r.GetUserId())
	return &iamv1.DeactivateUserResponse{}, nil
}

func (f *fakeDeactivation) ReactivateUser(_ context.Context, r *iamv1.ReactivateUserRequest) (*iamv1.ReactivateUserResponse, error) {
	f.reactivated = append(f.reactivated, r.GetUserId())
	return &iamv1.ReactivateUserResponse{}, nil
}

func TestDeactivate_WithYesCallsTheRPCAndReactivateUndoesIt(t *testing.T) {
	// Arrange
	fake := &fakeDeactivation{}
	f, stdout := optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, fake)
	})

	// Act
	err := clitest.Exec(t, optest.NewRootCmd(users.NewCommand(f)), stdout, "users", "deactivate", "--user", "user-9", "--yes")
	if err == nil {
		err = clitest.Exec(t, optest.NewRootCmd(users.NewCommand(f)), stdout, "users", "reactivate", "--user", "user-9")
	}

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(fake.deactivated) != 1 || fake.deactivated[0] != "user-9" || len(fake.reactivated) != 1 || fake.reactivated[0] != "user-9" {
		t.Fatalf("deactivated=%v reactivated=%v", fake.deactivated, fake.reactivated)
	}
}

func TestDeactivate_WithoutYesInANonInteractiveRunDoesNotCallTheRPC(t *testing.T) {
	fake := &fakeDeactivation{}
	f, stdout := optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, fake)
	})
	_ = clitest.Exec(t, optest.NewRootCmd(users.NewCommand(f)), stdout, "users", "deactivate", "--user", "user-9")
	if len(fake.deactivated) != 0 {
		t.Fatalf("deactivated %v without confirmation", fake.deactivated)
	}
}
