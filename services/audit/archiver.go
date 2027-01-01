package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
)

const (
	// defaultArchiveMargin is how far behind "now" the watermark trails.
	// Several writer replicas insert concurrently, so a row with an earlier
	// recorded_at can become visible after a later one; the margin is the time
	// we allow for that (audit-log-design.md 4.5節, provisional 10 minutes).
	defaultArchiveMargin = 10 * time.Minute

	defaultArchivePageSize = 1000

	// defaultMaxEventsPerObject bounds one NDJSON object (and the memory held
	// to build it). A larger run is split into several objects.
	defaultMaxEventsPerObject = 50_000

	archiveFailTimeout = 10 * time.Second
)

// ErrArchiveBusy is returned when another job holds the project's archive
// lock. It is expected under overlapping schedules, not a fault.
var ErrArchiveBusy = errors.New("audit: archive for this project is already running")

// ArchiverConfig tunes Archiver. Zero values take the defaults.
type ArchiverConfig struct {
	// Margin is how far behind now the watermark trails.
	Margin time.Duration
	// PageSize is how many events one ClickHouse read returns.
	PageSize int
	// MaxEventsPerObject bounds one NDJSON object.
	MaxEventsPerObject int
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// ArchiveResult describes one ArchiveProject call. Skipped means nothing was
// started, and SkipReason says why: archive is off for the project, or no time
// has passed the margin since the last run.
type ArchiveResult struct {
	RunID     string
	Watermark time.Time
	Events    int
	Objects   []string
	// ManifestKey is the signed manifest object; its signature is at ManifestKey + ".sig".
	ManifestKey string
	Skipped     bool
	SkipReason  string
}

// Archiver exports a project's audit events from ClickHouse to its bucket in
// Storage Service (audit-log-design.md 4.5節).
type Archiver struct {
	events ArchiveEventSource
	runs   ArchiveRuns
	lock   ArchiveLock
	store  ArchiveObjectStore
	signer auditarchive.Signer
	// policies is read again under the project lock, so the archive follows the
	// project's current setting (and bucket) rather than what a job listed earlier.
	policies PolicyReader
	cfg      ArchiverConfig
}

func NewArchiver(events ArchiveEventSource, runs ArchiveRuns, lock ArchiveLock, store ArchiveObjectStore, signer auditarchive.Signer, policies PolicyReader, cfg ArchiverConfig) *Archiver {
	if cfg.Margin <= 0 {
		cfg.Margin = defaultArchiveMargin
	}
	if cfg.PageSize <= 0 {
		cfg.PageSize = defaultArchivePageSize
	}
	if cfg.MaxEventsPerObject <= 0 {
		cfg.MaxEventsPerObject = defaultMaxEventsPerObject
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Archiver{events: events, runs: runs, lock: lock, store: store, signer: signer, policies: policies, cfg: cfg}
}

// ArchiveProject exports everything recorded after the project's last
// succeeded watermark, up to now minus the margin, writes the signed manifest
// that vouches for it, then records the run as succeeded so the next run
// starts there and links to this manifest. Any failure marks the run failed and
// leaves the watermark untouched, so the next run re-exports the same range.
// Objects of a failed run stay in the bucket (the credentials cannot delete
// them) but no manifest of the chain lists them.
//
// A window with no events still succeeds, with a manifest listing no objects:
// pruning needs the watermark to move past a quiet project's partitions
// (4.3節), and the manifest keeps the chain gap-free.
func (a *Archiver) ArchiveProject(ctx context.Context, projectID string) (ArchiveResult, error) {
	if projectID == "" {
		return ArchiveResult{}, errors.New("audit: archive: project_id is required")
	}

	release, ok, err := a.lock.TryLock(ctx, projectID)
	if err != nil {
		return ArchiveResult{}, fmt.Errorf("audit: archive lock for project %s: %w", projectID, err)
	}
	if !ok {
		return ArchiveResult{}, ErrArchiveBusy
	}
	defer release()

	// Read under the lock: OnProjectDeleted turns archive off and then probes this
	// lock, so a job that starts after that sees the policy off and writes nothing.
	policy, err := a.policies.Get(ctx, projectID)
	if err != nil {
		return ArchiveResult{}, fmt.Errorf("audit: archive: read policy of project %s: %w", projectID, err)
	}
	if !policy.ArchiveEnabled {
		return ArchiveResult{Skipped: true, SkipReason: "archive is not enabled for the project"}, nil
	}
	bucket := policy.ArchiveBucket
	if bucket == "" {
		return ArchiveResult{}, fmt.Errorf("audit: archive: project %s has archive enabled but no bucket", projectID)
	}

	through := a.cfg.Now().Add(-a.cfg.Margin).UTC().Truncate(time.Millisecond)
	last, hasLast, err := a.runs.LatestSucceeded(ctx, projectID)
	if err != nil {
		return ArchiveResult{}, fmt.Errorf("audit: archive: read last run of project %s: %w", projectID, err)
	}
	if hasLast && !through.After(last.Watermark) {
		return ArchiveResult{Skipped: true, SkipReason: "no time has passed the margin since the last run", Watermark: last.Watermark}, nil
	}

	run, err := a.runs.Begin(ctx, projectID, bucket, through)
	if err != nil {
		return ArchiveResult{}, fmt.Errorf("audit: archive: begin run for project %s: %w", projectID, err)
	}
	res, manifestHash, err := a.exportAndSeal(ctx, run, bucket, last, hasLast)
	if err != nil {
		return ArchiveResult{}, a.failRun(ctx, run.ID, err)
	}
	if err := a.runs.Succeed(ctx, run.ID, manifestHash, a.signer.KeyID()); err != nil {
		return ArchiveResult{}, fmt.Errorf("audit: archive: complete run %s: %w", run.ID, err)
	}
	return res, nil
}

// exportAndSeal writes the run's data objects, then its signed manifest, and
// returns the manifest's hash. The manifest goes last so that no manifest
// vouches for objects that were not written.
func (a *Archiver) exportAndSeal(ctx context.Context, run auditrepo.ArchiveRun, bucket string, last auditrepo.SucceededRun, hasLast bool) (ArchiveResult, string, error) {
	var after time.Time
	if hasLast {
		after = last.Watermark
	}
	res, objects, err := a.export(ctx, run, bucket, after, run.Watermark)
	if err != nil {
		return ArchiveResult{}, "", err
	}

	m := auditarchive.Manifest{
		ProjectID: run.ProjectID, RunID: run.ID, After: after, Watermark: run.Watermark,
		Objects: objects, Events: res.Events,
	}
	if hasLast {
		if last.Bucket == bucket {
			m.PreviousManifestSHA256 = last.ManifestSHA256
		} else {
			m.PreviousBucket, m.PreviousBucketManifestSHA256 = last.Bucket, last.ManifestSHA256
		}
	}
	signed, err := auditarchive.Sign(m, a.signer)
	if err != nil {
		return ArchiveResult{}, "", fmt.Errorf("audit: archive: %w", err)
	}
	// The verifying key goes into the bucket before the first manifest it signs:
	// at the start of a chain (first run, or a new bucket) and after a rotation.
	if !hasLast || last.Bucket != bucket || last.KeyID != a.signer.KeyID() {
		if err := a.publishKey(ctx, run.ProjectID, bucket); err != nil {
			return ArchiveResult{}, "", err
		}
	}
	manifestKey := archiveManifestKey(run.Watermark, run.ID)
	if err := a.store.Put(ctx, run.ProjectID, bucket, manifestKey, signed.Raw); err != nil {
		return ArchiveResult{}, "", fmt.Errorf("audit: archive: put %s: %w", manifestKey, err)
	}
	if err := a.store.Put(ctx, run.ProjectID, bucket, manifestKey+".sig", signed.Signature); err != nil {
		return ArchiveResult{}, "", fmt.Errorf("audit: archive: put %s.sig: %w", manifestKey, err)
	}
	res.ManifestKey = manifestKey
	return res, signed.Hash(), nil
}

// failRun records cause on the run and returns it. ctx may already be
// cancelled (that is often the cause), so the write uses its own deadline.
func (a *Archiver) failRun(ctx context.Context, runID string, cause error) error {
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), archiveFailTimeout)
	defer cancel()
	if err := a.runs.Fail(failCtx, runID, cause.Error()); err != nil {
		return errors.Join(cause, fmt.Errorf("audit: archive: record failure of run %s: %w", runID, err))
	}
	return cause
}

// export reads (after, through] page by page and writes it out in objects of
// at most MaxEventsPerObject events, returning what the manifest must list.
func (a *Archiver) export(ctx context.Context, run auditrepo.ArchiveRun, bucket string, after, through time.Time) (ArchiveResult, []auditarchive.Object, error) {
	res := ArchiveResult{RunID: run.ID, Watermark: through}
	var objects []auditarchive.Object
	var buf bytes.Buffer
	inObject := 0

	flush := func() error {
		if inObject == 0 {
			return nil
		}
		key := archiveObjectKey(through, run.ID, len(res.Objects)+1)
		if err := a.store.Put(ctx, run.ProjectID, bucket, key, buf.Bytes()); err != nil {
			return fmt.Errorf("audit: archive: put %s: %w", key, err)
		}
		res.Objects = append(res.Objects, key)
		objects = append(objects, auditarchive.Object{Key: key, SHA256: auditarchive.HashHex(buf.Bytes()), Events: inObject})
		// A fresh buffer, not Reset: the store may keep the slice it was given.
		buf = bytes.Buffer{}
		inObject = 0
		return nil
	}

	var cursor *auditchrepo.ExportCursor
	for {
		page, err := a.events.ListForExport(ctx, auditchrepo.ExportFilter{
			ProjectID: run.ProjectID, After: after, Through: through, Cursor: cursor, PageSize: a.cfg.PageSize,
		})
		if err != nil {
			return ArchiveResult{}, nil, fmt.Errorf("audit: archive: read events of project %s: %w", run.ProjectID, err)
		}
		for _, e := range page.Events {
			line, err := marshalArchiveEvent(e)
			if err != nil {
				return ArchiveResult{}, nil, err
			}
			buf.Write(line)
			buf.WriteByte('\n')
			inObject++
			res.Events++
			if inObject >= a.cfg.MaxEventsPerObject {
				if err := flush(); err != nil {
					return ArchiveResult{}, nil, err
				}
			}
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	if err := flush(); err != nil {
		return ArchiveResult{}, nil, err
	}
	return res, objects, nil
}

// publishKey writes the signing key's public half to audit/keys/<key id>.pem. A
// retired key's file is never removed (the credentials cannot delete), so old
// manifests stay verifiable after rotation.
func (a *Archiver) publishKey(ctx context.Context, projectID, bucket string) error {
	pemBytes, err := a.signer.PublicKeyPEM()
	if err != nil {
		return fmt.Errorf("audit: archive: encode the signing public key: %w", err)
	}
	key := archiveKeyObjectKey(a.signer.KeyID())
	if err := a.store.Put(ctx, projectID, bucket, key, pemBytes); err != nil {
		return fmt.Errorf("audit: archive: put %s: %w", key, err)
	}
	return nil
}
