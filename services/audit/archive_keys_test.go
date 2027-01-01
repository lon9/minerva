package audit

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditarchive"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

func newArchiveKeys(t *testing.T, n int) []auditarchive.PublicKey {
	t.Helper()
	var out []auditarchive.PublicKey
	for range n {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		pemBytes, err := auditarchive.MarshalPublicKeyPEM(pub)
		if err != nil {
			t.Fatalf("marshal key: %v", err)
		}
		out = append(out, auditarchive.PublicKey{KeyID: auditarchive.KeyIDFor(pub), Key: pub, PEM: pemBytes})
	}
	return out
}

func newKeyServer(t *testing.T, checker *fakeChecker, keys []auditarchive.PublicKey) *QueryServer {
	t.Helper()
	srv, err := NewQueryServer(QueryDeps{
		Events:      &fakeEventReader{},
		Policies:    &fakePolicyStore{},
		Authz:       checker,
		ArchiveKeys: keys,
	})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	return srv
}

func TestQueryServer_GetArchiveSigningKeysReturnsEveryConfiguredKeyInOrder(t *testing.T) {
	// Arrange: a retired key and the current one.
	keys := newArchiveKeys(t, 2)
	checker := &fakeChecker{allowed: true}
	srv := newKeyServer(t, checker, keys)

	// Act
	resp, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{ProjectId: testProject}, "user-1")))

	// Assert
	if err != nil {
		t.Fatalf("GetArchiveSigningKeys: %v", err)
	}
	got := resp.GetKeys()
	if len(got) != 2 {
		t.Fatalf("keys = %v, want 2", got)
	}
	for i, k := range keys {
		if got[i].GetKeyId() != k.KeyID || got[i].GetPublicKeyPem() != string(k.PEM) {
			t.Fatalf("key %d = %v, want %s with its PEM", i, got[i], k.KeyID)
		}
	}
}

func TestQueryServer_GetArchiveSigningKeysChecksAuditReadOnTheProject(t *testing.T) {
	// Arrange
	checker := &fakeChecker{allowed: true}
	srv := newKeyServer(t, checker, newArchiveKeys(t, 1))

	// Act
	if _, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{ProjectId: testProject}, "user-1"))); err != nil {
		t.Fatalf("GetArchiveSigningKeys: %v", err)
	}

	// Assert
	if len(checker.gotReqs) != 1 || checker.gotReqs[0].GetProjectId() != testProject || checker.gotReqs[0].GetPermissionKey() != PermissionAuditRead {
		t.Fatalf("CheckPermission calls = %v, want one for %s on %s", checker.gotReqs, PermissionAuditRead, testProject)
	}
}

func TestQueryServer_GetArchiveSigningKeysDeniesACallerWithoutAuditRead(t *testing.T) {
	// Arrange
	srv := newKeyServer(t, &fakeChecker{allowed: false}, newArchiveKeys(t, 1))

	// Act
	resp, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{ProjectId: testProject}, "user-1")))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied || resp != nil {
		t.Fatalf("resp = %v, err = %v, want PermissionDenied and no keys", resp, err)
	}
}

func TestQueryServer_GetArchiveSigningKeysRequiresAProject(t *testing.T) {
	// Arrange
	srv := newKeyServer(t, &fakeChecker{allowed: true}, newArchiveKeys(t, 1))

	// Act
	_, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{}, "user-1")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
}

func TestQueryServer_GetArchiveSigningKeysIsEmptyWhenNoKeyIsConfigured(t *testing.T) {
	// Arrange
	srv := newKeyServer(t, &fakeChecker{allowed: true}, nil)

	// Act
	resp, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{ProjectId: testProject}, "user-1")))

	// Assert
	if err != nil || len(resp.GetKeys()) != 0 {
		t.Fatalf("resp = %v, err = %v, want an empty list for a deployment that does not archive", resp, err)
	}
}
