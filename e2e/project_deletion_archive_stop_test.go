package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
	"github.com/lon9/minerva/services/audit"
)

// recordingArchiveDeps stands in for ClickHouse, the run table, the lock and
// the bucket: the test only asks which projects the archiver wrote for. The
// retention policies stay real (Postgres), because that is what the cascade
// flips.
type recordingArchiveDeps struct {
	mu    sync.Mutex
	begun []string
	puts  []string
}

func (d *recordingArchiveDeps) ListForExport(context.Context, auditchrepo.ExportFilter) (auditchrepo.ExportPage, error) {
	return auditchrepo.ExportPage{}, nil
}

func (d *recordingArchiveDeps) Begin(_ context.Context, projectID, bucket string, watermark time.Time) (auditrepo.ArchiveRun, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.begun = append(d.begun, projectID)
	return auditrepo.ArchiveRun{ID: "run-" + projectID, ProjectID: projectID, Bucket: bucket, Watermark: watermark}, nil
}

func (d *recordingArchiveDeps) Succeed(context.Context, string, string, string) error { return nil }
func (d *recordingArchiveDeps) Fail(context.Context, string, string) error            { return nil }

func (d *recordingArchiveDeps) LatestSucceeded(context.Context, string) (auditrepo.SucceededRun, bool, error) {
	return auditrepo.SucceededRun{}, false, nil
}

func (d *recordingArchiveDeps) TryLock(context.Context, string) (func(), bool, error) {
	return func() {}, true, nil
}

func (d *recordingArchiveDeps) Put(_ context.Context, projectID, _, key string, _ []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.puts = append(d.puts, projectID+"/"+key)
	return nil
}

func (d *recordingArchiveDeps) wrote(projectID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if slices.Contains(d.begun, projectID) {
		return true
	}
	for _, key := range d.puts {
		if strings.HasPrefix(key, projectID+"/") {
			return true
		}
	}
	return false
}

// TestProjectDeletionCascade_ArchiveJobWritesNothingForADeletedProject covers
// the last item of docs/todo/audit-log-implementation-todo.md's lifecycle section:
// once the cascade has run Audit's OnProjectDeleted, the archive Job must not
// start a run or write to the Project's bucket, while other Projects keep
// being archived.
func TestProjectDeletionCascade_ArchiveJobWritesNothingForADeletedProject(t *testing.T) {
	h := newCascadeHarness(t)
	h.requestDeletionAndExpireGracePeriod(t)
	for range 4 {
		h.tick(t)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate signing key: %v", err)
	}
	deps := &recordingArchiveDeps{}
	archiver := audit.NewArchiver(deps, deps, deps, deps, auditarchive.NewEd25519Signer(priv), h.auditPolicies,
		audit.ArchiverConfig{Now: func() time.Time { return h.now }})

	res, err := archiver.ArchiveProject(context.Background(), h.project.ID)
	if err != nil {
		t.Fatalf("ArchiveProject(deleted project): %v", err)
	}
	if !res.Skipped {
		t.Errorf("ArchiveProject(deleted project) = %+v, want Skipped", res)
	}
	if deps.wrote(h.project.ID) {
		t.Errorf("the archive Job started a run or wrote an object for the deleted Project: begun=%v puts=%v", deps.begun, deps.puts)
	}

	// The same Job still archives a Project whose archive is on, so the
	// assertion above is not vacuous.
	if _, err := archiver.ArchiveProject(context.Background(), cascadeOtherProjectID); err != nil {
		t.Fatalf("ArchiveProject(other project): %v", err)
	}
	if !deps.wrote(cascadeOtherProjectID) {
		t.Error("the archive Job wrote nothing for another Project whose archive is enabled")
	}
}
