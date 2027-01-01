package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/services/audit"
)

// setArchiveEnv sets the archive Job's env for one test: a complete valid
// configuration, with overrides applied last, and every archive-only variable
// cleared first so the host environment cannot leak in.
func setArchiveEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":            testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":                testDSN,
		"AUDIT_ADMIN_STORAGE_ADDR":            "http://traefik:8080",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "http://iam:8081",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":         "http://hydra/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":         "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":     "s3cret",
	})
	archiveOnly := map[string]string{
		"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE": "/etc/audit/signing.pem",
		"AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT":      "",
		"AUDIT_ADMIN_ARCHIVE_MARGIN":           "",
	}
	maps.Copy(archiveOnly, overrides)
	for k, v := range archiveOnly {
		t.Setenv(k, v)
	}
}

func TestLoadArchiveConfigReadsEverythingTheJobNeeds(t *testing.T) {
	// Arrange
	setArchiveEnv(t, map[string]string{
		"AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT": "http://s3.example",
		"AUDIT_ADMIN_ARCHIVE_MARGIN":      "15m",
	})

	// Act
	cfg, err := loadArchiveConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadArchiveConfig: %v", err)
	}
	if cfg.DatabaseURL != testDatabaseURL || cfg.ClickHouseDSN != testDSN {
		t.Fatalf("data stores = (%q, %q), want the runtime DSNs", cfg.DatabaseURL, cfg.ClickHouseDSN)
	}
	if cfg.Archive.StorageAddr != "http://traefik:8080" || cfg.Archive.HydraClientID != "audit-log-service" {
		t.Fatalf("archive wiring = %+v, want Storage and Hydra settings", cfg.Archive)
	}
	if cfg.SigningKeyFile != "/etc/audit/signing.pem" || cfg.S3Endpoint != "http://s3.example" || cfg.Margin != 15*time.Minute {
		t.Fatalf("job settings = (%q, %q, %v), want the configured values", cfg.SigningKeyFile, cfg.S3Endpoint, cfg.Margin)
	}
}

func TestLoadArchiveConfigDefaultsTheMarginToTenMinutes(t *testing.T) {
	// Arrange
	setArchiveEnv(t, nil)

	// Act
	cfg, err := loadArchiveConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadArchiveConfig: %v", err)
	}
	if cfg.Margin != 10*time.Minute {
		t.Fatalf("Margin = %v, want 10m (audit-log-design.md 4.5節)", cfg.Margin)
	}
}

func TestLoadArchiveConfigRequiresEachSetting(t *testing.T) {
	for _, name := range []string{
		"AUDIT_ADMIN_DATABASE_URL",
		"AUDIT_CLICKHOUSE_DSN",
		"AUDIT_ADMIN_STORAGE_ADDR",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET",
		"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setArchiveEnv(t, nil)
			t.Setenv(name, "")

			// Act
			_, err := loadArchiveConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("loadArchiveConfig without %s = %v, want an error naming it", name, err)
			}
		})
	}
}

func TestLoadArchiveConfigRejectsANonPositiveMargin(t *testing.T) {
	// Arrange
	setArchiveEnv(t, map[string]string{"AUDIT_ADMIN_ARCHIVE_MARGIN": "0s"})

	// Act
	_, err := loadArchiveConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_ADMIN_ARCHIVE_MARGIN") {
		t.Fatalf("loadArchiveConfig = %v, want an error naming AUDIT_ADMIN_ARCHIVE_MARGIN", err)
	}
}

func TestLoadArchiveConfigErrorsNeverEchoCredentials(t *testing.T) {
	// Arrange
	setArchiveEnv(t, map[string]string{"AUDIT_ADMIN_ARCHIVE_MARGIN": "bogus"})

	// Act
	_, err := loadArchiveConfig()

	// Assert
	if err == nil {
		t.Fatal("loadArchiveConfig accepted a bogus margin")
	}
	for _, secret := range []string{"s3cret", "audit_runtime:pw", "audit:audit@"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error %q leaks %q", err, secret)
		}
	}
}

func TestLoadSignerReadsAPEMKeyFile(t *testing.T) {
	// Arrange
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pemBytes, err := auditarchive.MarshalPrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "signing.pem")
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	// Act
	signer, err := loadSigner(path)

	// Assert
	if err != nil {
		t.Fatalf("loadSigner: %v", err)
	}
	if signer.KeyID() != auditarchive.NewEd25519Signer(priv).KeyID() {
		t.Fatalf("KeyID = %q, want the key's own id", signer.KeyID())
	}
}

func TestLoadSignerRejectsAMissingOrMalformedFile(t *testing.T) {
	// Arrange
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	if err := os.WriteFile(garbage, []byte("not a key"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Act / Assert
	if _, err := loadSigner(filepath.Join(t.TempDir(), "absent.pem")); err == nil {
		t.Fatal("a missing key file was accepted")
	}
	if _, err := loadSigner(garbage); err == nil {
		t.Fatal("a malformed key file was accepted")
	}
}

type fakePolicyLister struct {
	policies []auditrepo.RetentionPolicy
	err      error
}

func (f fakePolicyLister) ListArchiveEnabled(context.Context) ([]auditrepo.RetentionPolicy, error) {
	return f.policies, f.err
}

type archiveCall struct{ project string }

type fakeProjectArchiver struct {
	calls   []archiveCall
	results map[string]error
}

func (f *fakeProjectArchiver) ArchiveProject(_ context.Context, projectID string) (audit.ArchiveResult, error) {
	f.calls = append(f.calls, archiveCall{projectID})
	return audit.ArchiveResult{RunID: "run-" + projectID}, f.results[projectID]
}

func policies(ids ...string) []auditrepo.RetentionPolicy {
	var out []auditrepo.RetentionPolicy
	for _, id := range ids {
		out = append(out, auditrepo.RetentionPolicy{ProjectID: id, ArchiveEnabled: true, ArchiveBucket: "bucket-" + id})
	}
	return out
}

func TestArchiveAllArchivesEachEnabledProject(t *testing.T) {
	// Arrange
	archiver := &fakeProjectArchiver{}

	// Act
	err := archiveAll(context.Background(), observability.NewLogger(&bytes.Buffer{}), fakePolicyLister{policies: policies("a", "b")}, archiver)

	// Assert
	if err != nil {
		t.Fatalf("archiveAll: %v", err)
	}
	want := []archiveCall{{"a"}, {"b"}}
	if len(archiver.calls) != 2 || archiver.calls[0] != want[0] || archiver.calls[1] != want[1] {
		t.Fatalf("calls = %v, want %v", archiver.calls, want)
	}
}

func TestArchiveAllTreatsABusyProjectAsASkipNotAFailure(t *testing.T) {
	// Arrange
	archiver := &fakeProjectArchiver{results: map[string]error{"a": audit.ErrArchiveBusy}}

	// Act
	err := archiveAll(context.Background(), observability.NewLogger(&bytes.Buffer{}), fakePolicyLister{policies: policies("a", "b")}, archiver)

	// Assert
	if err != nil {
		t.Fatalf("archiveAll = %v, want nil: another job holding a project's lock is expected", err)
	}
	if len(archiver.calls) != 2 {
		t.Fatalf("calls = %v, want both projects attempted", archiver.calls)
	}
}

func TestArchiveAllKeepsGoingPastAFailureAndReportsEveryFailedProject(t *testing.T) {
	// Arrange
	archiver := &fakeProjectArchiver{results: map[string]error{
		"a": errors.New("storage unreachable"),
		"c": errors.New("clickhouse timeout"),
	}}

	// Act
	err := archiveAll(context.Background(), observability.NewLogger(&bytes.Buffer{}), fakePolicyLister{policies: policies("a", "b", "c")}, archiver)

	// Assert
	if err == nil {
		t.Fatal("archiveAll = nil, want an error so the Job is marked failed and retried")
	}
	if len(archiver.calls) != 3 {
		t.Fatalf("calls = %v, want every project attempted despite the first failure", archiver.calls)
	}
	for _, want := range []string{"a", "c", "storage unreachable", "clickhouse timeout"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "bucket-b") {
		t.Fatalf("error %q mentions the project that succeeded", err)
	}
}

func TestArchiveAllReturnsTheListingError(t *testing.T) {
	// Arrange
	archiver := &fakeProjectArchiver{}

	// Act
	err := archiveAll(context.Background(), observability.NewLogger(&bytes.Buffer{}), fakePolicyLister{err: errors.New("postgres down")}, archiver)

	// Assert
	if err == nil || len(archiver.calls) != 0 {
		t.Fatalf("err = %v with %d calls, want the listing error and no archiving", err, len(archiver.calls))
	}
}

func TestArchiveAllWithNoEnabledProjectsDoesNothing(t *testing.T) {
	// Arrange
	archiver := &fakeProjectArchiver{}

	// Act
	err := archiveAll(context.Background(), observability.NewLogger(&bytes.Buffer{}), fakePolicyLister{}, archiver)

	// Assert
	if err != nil || len(archiver.calls) != 0 {
		t.Fatalf("err = %v with %d calls, want a quiet no-op", err, len(archiver.calls))
	}
}

func TestExecuteArchiveNeedsItsOwnConfig(t *testing.T) {
	// Arrange: the serving config is complete, but the archive Job needs a signing key.
	setArchiveEnv(t, map[string]string{"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE": ""})

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"archive"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE") {
		t.Fatalf("execute(archive) = %v, want a missing AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE error", err)
	}
}

func TestExecuteArchiveRefusesExtraArguments(t *testing.T) {
	// Arrange
	setArchiveEnv(t, nil)

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"archive", "--all"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("execute(archive --all) = %v, want a usage error", err)
	}
}

func TestLoadArchiveKeysIsEmptyWhenNoFileIsConfigured(t *testing.T) {
	// Act
	keys, err := loadArchiveKeys("")

	// Assert
	if err != nil || len(keys) != 0 {
		t.Fatalf("loadArchiveKeys(\"\") = (%v, %v), want no keys and no error: a deployment may not archive", keys, err)
	}
}

func TestLoadArchiveKeysReadsABundleOfPublicKeys(t *testing.T) {
	// Arrange
	var bundle []byte
	var ids []string
	for range 2 {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		block, err := auditarchive.MarshalPublicKeyPEM(pub)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		bundle = append(bundle, block...)
		ids = append(ids, auditarchive.KeyIDFor(pub))
	}
	path := filepath.Join(t.TempDir(), "keys.pem")
	if err := os.WriteFile(path, bundle, 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	// Act
	keys, err := loadArchiveKeys(path)

	// Assert
	if err != nil || len(keys) != 2 || keys[0].KeyID != ids[0] || keys[1].KeyID != ids[1] {
		t.Fatalf("loadArchiveKeys = (%+v, %v), want both keys in file order", keys, err)
	}
}

func TestLoadArchiveKeysRefusesAMissingOrInvalidFileSoTheServerDoesNotStartWithWrongKeys(t *testing.T) {
	// Arrange
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	privPEM, err := auditarchive.MarshalPrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("marshal private: %v", err)
	}
	withPrivate := filepath.Join(t.TempDir(), "private.pem")
	if err := os.WriteFile(withPrivate, privPEM, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Act / Assert
	if _, err := loadArchiveKeys(filepath.Join(t.TempDir(), "absent.pem")); err == nil {
		t.Fatal("a missing keys file was accepted")
	}
	if _, err := loadArchiveKeys(withPrivate); err == nil {
		t.Fatal("a file holding a private key was accepted: it would be served to tenants")
	}
}

func TestLoadConfigReadsTheArchivePublicKeysFile(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
	})
	t.Setenv("AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE", "/etc/audit/public-keys.pem")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil || cfg.ArchivePublicKeysFile != "/etc/audit/public-keys.pem" {
		t.Fatalf("loadConfig = (%q, %v), want the configured keys file", cfg.ArchivePublicKeysFile, err)
	}
}
