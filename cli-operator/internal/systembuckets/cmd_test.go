package systembuckets_test

import (
	"strings"
	"testing"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

func TestEnsure_SendsPurposeAndVersioningAndPrintsBucket(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "system-buckets", "ensure", "--purpose", "blobs", "--versioning")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotEnsure.GetPurpose() != "blobs" || !admin.gotEnsure.GetVersioningEnabled() {
		t.Errorf("request = %v", admin.gotEnsure)
	}
	if !strings.Contains(stdout.String(), "sys-registry-blobs") {
		t.Errorf("output = %q, want the bucket name", stdout.String())
	}
}

func TestCredentials_SendsAccessesAndWarnsBeforePrintingSecret(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "system-buckets", "credentials", "--purpose", "blobs", "--access", "read,write")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotCreds
	if got.GetPurpose() != "blobs" || len(got.GetAccesses()) != 2 ||
		got.GetAccesses()[0] != storagev1.DataAccess_DATA_ACCESS_READ || got.GetAccesses()[1] != storagev1.DataAccess_DATA_ACCESS_WRITE {
		t.Errorf("request = %v", got)
	}
	out := stdout.String()
	if !strings.Contains(strings.ToLower(out), "secret") {
		t.Errorf("output = %q, want a warning that the output contains a secret", out)
	}
	if !strings.Contains(out, "s3cr3t-value") {
		t.Errorf("output = %q, want the secret access key", out)
	}
}

func TestCredentials_RejectsUnknownAccess(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "system-buckets", "credentials", "--purpose", "blobs", "--access", "admin")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "read") {
		t.Fatalf("err = %v, want an error naming the valid accesses", err)
	}
	if admin.gotCreds != nil {
		t.Errorf("server was called; want no call for an invalid access")
	}
}

func TestExpirePrefix_SendsEveryField(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "system-buckets", "expire-prefix", "--purpose", "backups", "--prefix", "db-1/", "--days", "7")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotExpire
	if got.GetPurpose() != "backups" || got.GetPrefix() != "db-1/" || got.GetExpireAfterDays() != 7 {
		t.Errorf("request = %v", got)
	}
}
