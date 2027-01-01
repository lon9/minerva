package pubsub_test

import (
	"context"
	"strings"
	"testing"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type fakeAdmin struct {
	pubsubv1.UnimplementedPubSubPlatformAdminServiceServer

	accounts     []*pubsubv1.PubSubAccount
	gotList      *pubsubv1.ListAllAccountsRequest
	gotSuspend   *pubsubv1.SuspendAccountRequest
	gotResume    *pubsubv1.ResumeAccountRequest
	suspendCalls int
}

func (f *fakeAdmin) ListAllAccounts(_ context.Context, r *pubsubv1.ListAllAccountsRequest) (*pubsubv1.ListAllAccountsResponse, error) {
	f.gotList = r
	return &pubsubv1.ListAllAccountsResponse{Accounts: f.accounts}, nil
}

func (f *fakeAdmin) SuspendAccount(_ context.Context, r *pubsubv1.SuspendAccountRequest) (*pubsubv1.PubSubAccount, error) {
	f.suspendCalls++
	f.gotSuspend = r
	return &pubsubv1.PubSubAccount{ProjectId: r.ProjectId, Suspended: true, SuspendReason: r.Reason}, nil
}

func (f *fakeAdmin) ResumeAccount(_ context.Context, r *pubsubv1.ResumeAccountRequest) (*pubsubv1.PubSubAccount, error) {
	f.gotResume = r
	return &pubsubv1.PubSubAccount{ProjectId: r.ProjectId}, nil
}

func TestAccountsList_PrintsAccountsAndPassesFilters(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{accounts: []*pubsubv1.PubSubAccount{
		{ProjectId: "proj-a", State: "ACTIVE", Suspended: true, SuspendReason: "abuse"},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "pubsub", "accounts", "list", "--project", "proj-a", "--suspended-only")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotList.ProjectId != "proj-a" || !admin.gotList.SuspendedOnly {
		t.Errorf("request = %v, want project and suspended_only passed through", admin.gotList)
	}
	for _, want := range []string{"PROJECT_ID", "STATE", "proj-a", "ACTIVE", "abuse"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestAccountsSuspend_SendsProjectAndReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "pubsub", "accounts", "suspend", "--project", "proj-a", "--reason", "abuse report #7", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotSuspend.ProjectId != "proj-a" || admin.gotSuspend.Reason != "abuse report #7" {
		t.Errorf("request = %v", admin.gotSuspend)
	}
}

func TestAccountsSuspend_RequiresReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "pubsub", "accounts", "suspend", "--project", "proj-a", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error for a missing --reason, got nil")
	}
	if admin.suspendCalls != 0 {
		t.Errorf("server was called %d times, want 0", admin.suspendCalls)
	}
}

func TestAccountsResume_SendsProjectID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "pubsub", "accounts", "resume", "--project", "proj-a")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotResume.ProjectId != "proj-a" {
		t.Errorf("request = %v", admin.gotResume)
	}
}

func TestAccountsSuspendAndResume_LongHelpNotesTrustedSystemServiceOnly(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	for _, sub := range []string{"suspend", "resume"} {
		stdout.Reset()

		// Act
		_ = execCommand(t, f, stdout, "pubsub", "accounts", sub, "--help")

		// Assert
		if !strings.Contains(stdout.String(), "trusted system service") {
			t.Errorf("%s help does not mention trusted system service:\n%s", sub, stdout.String())
		}
	}
}
