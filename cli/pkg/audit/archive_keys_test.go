package audit_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

type fakeArchiveKeysServer struct {
	auditv1.UnimplementedAuditServiceServer

	gotReq *auditv1.GetArchiveSigningKeysRequest
	err    error
}

func (f *fakeArchiveKeysServer) GetArchiveSigningKeys(_ context.Context, req *auditv1.GetArchiveSigningKeysRequest) (*auditv1.GetArchiveSigningKeysResponse, error) {
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	return &auditv1.GetArchiveSigningKeysResponse{Keys: []*auditv1.ArchiveSigningKey{
		{KeyId: "ed25519-aaaa", PublicKeyPem: "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"},
		{KeyId: "ed25519-bbbb", PublicKeyPem: "-----BEGIN PUBLIC KEY-----\nBBBB\n-----END PUBLIC KEY-----\n"},
	}}, nil
}

func TestArchiveKeys_ListsEveryKeyIDForTheProject(t *testing.T) {
	// Arrange
	fake := &fakeArchiveKeysServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "archive-keys", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotReq.ProjectId != "proj-1" {
		t.Errorf("request project_id = %q, want proj-1", fake.gotReq.ProjectId)
	}
	out := stdout.String()
	if !strings.Contains(out, "ed25519-aaaa") || !strings.Contains(out, "ed25519-bbbb") {
		t.Errorf("output = %q, want both key ids", out)
	}
}

func TestArchiveKeys_PemFlagPrintsAConcatenatedBundleAndNothingElse(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "archive-keys", "--project", "proj-1", "--pem")

	// Assert: the output can be saved as a keys file as is.
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	want := "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n-----BEGIN PUBLIC KEY-----\nBBBB\n-----END PUBLIC KEY-----\n"
	if stdout.String() != want {
		t.Errorf("output = %q, want %q", stdout.String(), want)
	}
}

func TestArchiveKeys_PropagatesPermissionDenied(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{err: status.Error(codes.PermissionDenied, "no audit.read")})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "archive-keys", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error for a denied caller")
	}
}

func TestArchiveKeys_RequiresProject(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "archive-keys")

	// Assert
	if err == nil {
		t.Fatal("expected an error without --project")
	}
}
