package audit_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

type fakeRetentionServer struct {
	auditv1.UnimplementedAuditServiceServer

	gotGetReq    *auditv1.GetRetentionPolicyRequest
	gotUpdateReq *auditv1.UpdateRetentionPolicyRequest
	getErr       error
	updateErr    error
	warnings     []string
}

func (f *fakeRetentionServer) GetRetentionPolicy(ctx context.Context, req *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	f.gotGetReq = req
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &auditv1.RetentionPolicy{ProjectId: req.ProjectId, RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, Etag: "r1"}, nil
}

func (f *fakeRetentionServer) UpdateRetentionPolicy(ctx context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	f.gotUpdateReq = req
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return &auditv1.RetentionPolicy{ProjectId: req.ProjectId, RetentionClass: req.GetResource().GetRetentionClass(), ArchiveEnabled: req.GetResource().GetArchiveEnabled(), Warnings: f.warnings}, nil
}

func TestRetentionGet_PrintsPolicy(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "get", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotGetReq.ProjectId != "proj-1" {
		t.Errorf("GetRetentionPolicy saw ProjectId = %q, want proj-1", fake.gotGetReq.ProjectId)
	}
	if !strings.Contains(stdout.String(), "90d") {
		t.Errorf("output = %q, want the retention class", stdout.String())
	}
}

func TestRetentionGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{getErr: status.Error(codes.PermissionDenied, "no audit.retentionpolicies.read")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "get", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(retention get, permission denied): want error, got nil")
	}
}

func TestRetentionUpdate_SendsAllFields(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "update",
		"--project", "proj-1",
		"--retention-class", "30d",
		"--archive-enabled=false",
		"--confirm-archive-disable", "proj-1",
	)

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotUpdateReq.ProjectId != "proj-1" {
		t.Errorf("UpdateRetentionPolicy saw ProjectId = %q, want proj-1", fake.gotUpdateReq.ProjectId)
	}
	if fake.gotUpdateReq.Resource.RetentionClass != auditv1.RetentionClass_RETENTION_CLASS_30D {
		t.Errorf("UpdateRetentionPolicy saw RetentionClass = %v, want 30D", fake.gotUpdateReq.Resource.RetentionClass)
	}
	if fake.gotUpdateReq.Resource.Etag != "r1" {
		t.Errorf("UpdateRetentionPolicy saw etag = %q, want the one just read", fake.gotUpdateReq.Resource.Etag)
	}
	if fake.gotUpdateReq.ConfirmArchiveDisable != "proj-1" {
		t.Errorf("UpdateRetentionPolicy saw ConfirmArchiveDisable = %q, want proj-1", fake.gotUpdateReq.ConfirmArchiveDisable)
	}
	if !strings.Contains(stdout.String(), "30d") {
		t.Errorf("output = %q, want the new retention class", stdout.String())
	}
}

func TestRetentionUpdate_RejectsUnknownRetentionClass(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "update", "--project", "proj-1", "--retention-class", "forever")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(retention update, unknown retention-class): want error, got nil")
	}
	if fake.gotUpdateReq != nil {
		t.Error("UpdateRetentionPolicy was called despite an invalid --retention-class")
	}
}

func TestRetentionUpdate_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{updateErr: status.Error(codes.InvalidArgument, "confirm_archive_disable required")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "update", "--project", "proj-1", "--retention-class", "90d")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(retention update, invalid argument): want error, got nil")
	}
}

func TestRetentionUpdate_SendsArchiveBucketAndShowsItInOutput(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "retention", "update",
		"--project", "proj-1",
		"--retention-class", "90d",
		"--archive-enabled",
		"--archive-bucket", "audit-archive",
	)

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotUpdateReq.Resource.ArchiveBucket != "audit-archive" {
		t.Errorf("UpdateRetentionPolicy saw ArchiveBucket = %q, want audit-archive", fake.gotUpdateReq.Resource.ArchiveBucket)
	}
	if !strings.Contains(stdout.String(), "ARCHIVE_BUCKET") {
		t.Errorf("output = %q, want an ARCHIVE_BUCKET column", stdout.String())
	}
}

func TestRetentionUpdate_PrintsServerWarningsToStderrNotStdout(t *testing.T) {
	// Arrange
	fake := &fakeRetentionServer{warnings: []string{"bucket is not versioned"}}
	f, stdout := newTestFactory(t, fake)
	var stderr bytes.Buffer
	root := newTestRootCmd(f)
	root.SetOut(stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"audit", "retention", "update", "--project", "proj-1", "--retention-class", "90d", "--archive-enabled", "--archive-bucket", "b"})

	// Act
	err := root.ExecuteContext(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ExecuteContext: %v", err)
	}
	if !strings.Contains(stderr.String(), "Warning: bucket is not versioned") {
		t.Errorf("stderr = %q, want the warning", stderr.String())
	}
	if strings.Contains(stdout.String(), "not versioned") {
		t.Errorf("stdout = %q, must stay machine-readable", stdout.String())
	}
}
