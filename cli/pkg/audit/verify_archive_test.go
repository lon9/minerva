package audit_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditarchive"
)

// writeSyncedBucket signs a chain of n manifests with a fresh key and lays it out
// under a directory the way `aws s3 sync` would leave a bucket. It returns the
// directory and a file holding the key's PEM.
func writeSyncedBucket(t *testing.T, n int) (dir, keysFile string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer := auditarchive.NewEd25519Signer(priv)
	dir = t.TempDir()
	write := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	prevHash, prevWatermark := "", time.Time{}
	for i := 1; i <= n; i++ {
		run := "run-" + string(rune('0'+i))
		key := "audit/2026/10/" + run + "-0001.ndjson"
		content := "events of " + run + "\n"
		write(key, []byte(content))
		watermark := time.Date(2026, 10, 7, 11+i, 0, 0, 0, time.UTC)
		sm, err := auditarchive.Sign(auditarchive.Manifest{
			ProjectID: "proj-1", RunID: run, After: prevWatermark, Watermark: watermark,
			Objects:                []auditarchive.Object{{Key: key, SHA256: auditarchive.HashHex([]byte(content)), Events: 4}},
			Events:                 4,
			PreviousManifestSHA256: prevHash,
		}, signer)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		write("audit/2026/10/"+run+"-manifest.json", sm.Raw)
		write("audit/2026/10/"+run+"-manifest.json.sig", sm.Signature)
		prevHash, prevWatermark = sm.Hash(), watermark
	}
	pemBytes, err := auditarchive.MarshalPublicKeyPEM(pub)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keysFile = filepath.Join(t.TempDir(), "keys.pem")
	if err := os.WriteFile(keysFile, pemBytes, 0o644); err != nil {
		t.Fatalf("write keys: %v", err)
	}
	return dir, keysFile
}

func TestVerifyArchive_ReportsAVerifiedBucketWithoutContactingThePlatform(t *testing.T) {
	// Arrange: no server behind the factory's endpoint is needed.
	dir, keys := writeSyncedBucket(t, 2)
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "verify-archive", "--dir", dir, "--keys", keys)

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "2 manifests") || !strings.Contains(stdout.String(), "8 events") {
		t.Errorf("output = %q, want the verified counts", stdout.String())
	}
}

func TestVerifyArchive_FailsWhenADataObjectWasReplaced(t *testing.T) {
	// Arrange
	dir, keys := writeSyncedBucket(t, 2)
	if err := os.WriteFile(filepath.Join(dir, "audit/2026/10/run-1-0001.ndjson"), []byte("forged\n"), 0o644); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "verify-archive", "--dir", dir, "--keys", keys)

	// Assert
	if err == nil {
		t.Fatalf("a tampered bucket verified; output:\n%s", stdout.String())
	}
}

func TestVerifyArchive_FailsWhenTheKeysFileHoldsNoKeyThatSigned(t *testing.T) {
	// Arrange
	dir, _ := writeSyncedBucket(t, 1)
	_, otherKeys := writeSyncedBucket(t, 1)
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "verify-archive", "--dir", dir, "--keys", otherKeys)

	// Assert
	if err == nil {
		t.Fatal("a bucket signed by a key outside the trusted file verified")
	}
}

func TestVerifyArchive_RequiresDirAndKeys(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeArchiveKeysServer{})

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "verify-archive")

	// Assert
	if err == nil {
		t.Fatal("expected an error without --dir and --keys")
	}
}
