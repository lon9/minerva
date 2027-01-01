package audit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
)

const (
	archiveProject = "proj-1"
	archiveBucket  = "audit-archive"
)

var archiveNow = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

// fakeExportSource serves a fixed event set the way ClickHouse would: only
// (After, Through], oldest recorded first, keyset paginated.
type fakeExportSource struct {
	mu      sync.Mutex
	events  []auditchrepo.Event
	filters []auditchrepo.ExportFilter
}

func (s *fakeExportSource) ListForExport(_ context.Context, f auditchrepo.ExportFilter) (auditchrepo.ExportPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filters = append(s.filters, f)
	var matched []auditchrepo.Event
	for _, e := range s.events {
		if e.ProjectID != f.ProjectID || e.RecordedAt.After(f.Through) {
			continue
		}
		if !f.After.IsZero() && !e.RecordedAt.After(f.After) {
			continue
		}
		if f.Cursor != nil && !e.RecordedAt.After(f.Cursor.RecordedAt) && (!e.RecordedAt.Equal(f.Cursor.RecordedAt) || e.ID <= f.Cursor.ID) {
			continue
		}
		matched = append(matched, e)
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].RecordedAt.Equal(matched[j].RecordedAt) {
			return matched[i].RecordedAt.Before(matched[j].RecordedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	size := f.PageSize
	if size <= 0 || size > 1000 {
		size = 1000
	}
	if len(matched) <= size {
		return auditchrepo.ExportPage{Events: matched}, nil
	}
	last := matched[size-1]
	return auditchrepo.ExportPage{Events: matched[:size], Next: &auditchrepo.ExportCursor{RecordedAt: last.RecordedAt, ID: last.ID}}, nil
}

// fakeArchiveRuns keeps runs in memory with the repository's semantics.
type fakeArchiveRuns struct {
	mu     sync.Mutex
	runs   []*auditrepo.ArchiveRun
	hashes map[string]string
	keyIDs map[string]string
	errors map[string]string
	seq    int
}

func newFakeArchiveRuns() *fakeArchiveRuns {
	return &fakeArchiveRuns{errors: map[string]string{}, hashes: map[string]string{}, keyIDs: map[string]string{}}
}

func (r *fakeArchiveRuns) Begin(_ context.Context, projectID, bucket string, watermark time.Time) (auditrepo.ArchiveRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	run := &auditrepo.ArchiveRun{ID: fmt.Sprintf("run-%02d", r.seq), ProjectID: projectID, Bucket: bucket, Watermark: watermark, Status: "running"}
	r.runs = append(r.runs, run)
	return *run, nil
}

func (r *fakeArchiveRuns) finish(id, status, msg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, run := range r.runs {
		if run.ID == id && run.Status == "running" {
			run.Status = status
			r.errors[id] = msg
			return nil
		}
	}
	return auditrepo.ErrArchiveRunNotRunning
}

func (r *fakeArchiveRuns) Succeed(_ context.Context, id, manifestSHA256, keyID string) error {
	if err := r.finish(id, "succeeded", ""); err != nil {
		return err
	}
	r.mu.Lock()
	r.hashes[id] = manifestSHA256
	r.keyIDs[id] = keyID
	r.mu.Unlock()
	return nil
}

func (r *fakeArchiveRuns) Fail(_ context.Context, id, msg string) error {
	return r.finish(id, "failed", msg)
}

func (r *fakeArchiveRuns) LatestSucceeded(_ context.Context, projectID string) (auditrepo.SucceededRun, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *auditrepo.ArchiveRun
	for _, run := range r.runs {
		if run.ProjectID == projectID && run.Status == "succeeded" && (best == nil || run.Watermark.After(best.Watermark)) {
			best = run
		}
	}
	if best == nil {
		return auditrepo.SucceededRun{}, false, nil
	}
	return auditrepo.SucceededRun{Watermark: best.Watermark, Bucket: best.Bucket, ManifestSHA256: r.hashes[best.ID], KeyID: r.keyIDs[best.ID]}, true, nil
}

func (r *fakeArchiveRuns) statuses() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.runs))
	for i, run := range r.runs {
		out[i] = run.Status
	}
	return out
}

// fakeArchivePolicies serves the project's current retention policy, as
// Postgres would, so a test can change it between runs.
type fakeArchivePolicies struct {
	mu      sync.Mutex
	enabled bool
	bucket  string
	err     error
}

func (p *fakeArchivePolicies) Get(_ context.Context, projectID string) (auditrepo.RetentionPolicy, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return auditrepo.RetentionPolicy{}, p.err
	}
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: "90d", ArchiveEnabled: p.enabled, ArchiveBucket: p.bucket}, nil
}

func (p *fakeArchivePolicies) set(enabled bool, bucket string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enabled, p.bucket = enabled, bucket
}

type fakeArchiveLock struct {
	held     bool
	err      error
	onTry    func()
	released int
}

func (l *fakeArchiveLock) TryLock(context.Context, string) (func(), bool, error) {
	if l.onTry != nil {
		l.onTry()
	}
	if l.err != nil {
		return nil, false, l.err
	}
	if l.held {
		return nil, false, nil
	}
	return func() { l.released++ }, true, nil
}

type putCall struct {
	project, bucket, key string
	data                 []byte
}

type fakeObjectStore struct {
	mu            sync.Mutex
	puts          []putCall
	fails         bool
	failKeySuffix string
}

func (s *fakeObjectStore) Put(_ context.Context, project, bucket, key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fails || (s.failKeySuffix != "" && strings.HasSuffix(key, s.failKeySuffix)) {
		return errors.New("storage unreachable")
	}
	s.puts = append(s.puts, putCall{project, bucket, key, data})
	return nil
}

// dataPuts are the NDJSON objects, without manifests and signatures.
func (s *fakeObjectStore) dataPuts() []putCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []putCall
	for _, p := range s.puts {
		if strings.HasSuffix(p.key, ".ndjson") {
			out = append(out, p)
		}
	}
	return out
}

func (s *fakeObjectStore) keys() []string {
	var out []string
	for _, p := range s.dataPuts() {
		out = append(out, p.key)
	}
	return out
}

// keyCopies returns the public key objects written to bucket, by key.
func (s *fakeObjectStore) keyCopies(bucket string) map[string][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]byte{}
	for _, p := range s.puts {
		if p.bucket == bucket && strings.HasPrefix(p.key, "audit/keys/") {
			out[p.key] = p.data
		}
	}
	return out
}

// putCount counts writes of key into bucket.
func (s *fakeObjectStore) putCount(bucket, key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.puts {
		if p.bucket == bucket && p.key == key {
			n++
		}
	}
	return n
}

// content returns what is stored under key in bucket.
func (s *fakeObjectStore) content(bucket, key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range slices.Backward(s.puts) {
		if v.bucket == bucket && v.key == key {
			return v.data, true
		}
	}
	return nil, false
}

// chain collects bucket's signed manifests in watermark order, as a tenant listing the bucket would.
func (s *fakeObjectStore) chain(t *testing.T, bucket string) []auditarchive.SignedManifest {
	t.Helper()
	s.mu.Lock()
	var keys []string
	for _, p := range s.puts {
		if p.bucket == bucket && strings.HasSuffix(p.key, "-manifest.json") {
			keys = append(keys, p.key)
		}
	}
	s.mu.Unlock()
	sort.Strings(keys)
	var out []auditarchive.SignedManifest
	for _, k := range keys {
		raw, _ := s.content(bucket, k)
		sig, ok := s.content(bucket, k+".sig")
		if !ok {
			t.Fatalf("manifest %s has no signature object", k)
		}
		out = append(out, auditarchive.SignedManifest{Raw: raw, Signature: sig})
	}
	return out
}

// hasher reads objects back out of bucket, as a tenant verifying would.
func (s *fakeObjectStore) hasher(bucket string) auditarchive.ObjectHasher {
	return func(key string) (string, error) {
		data, ok := s.content(bucket, key)
		if !ok {
			return "", auditarchive.ErrObjectMissing
		}
		return auditarchive.HashHex(data), nil
	}
}

// lines returns every NDJSON line written, in key order.
func (s *fakeObjectStore) lines(t *testing.T) []map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	puts := append([]putCall(nil), s.puts...)
	sort.Slice(puts, func(i, j int) bool { return puts[i].key < puts[j].key })
	var out []map[string]any
	for _, p := range puts {
		if !strings.HasSuffix(p.key, ".ndjson") {
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(p.data))
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Fatalf("object %s holds a non-JSON line %q: %v", p.key, sc.Text(), err)
			}
			out = append(out, m)
		}
	}
	return out
}

type archiveHarness struct {
	source *fakeExportSource
	runs   *fakeArchiveRuns
	lock   *fakeArchiveLock
	store  *fakeObjectStore
	policy *fakeArchivePolicies
	signer *auditarchive.Ed25519Signer
	keys   auditarchive.KeySet
	now    time.Time
}

func newArchiveHarness(events ...auditchrepo.Event) *archiveHarness {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	signer := auditarchive.NewEd25519Signer(priv)
	return &archiveHarness{
		signer: signer,
		keys:   auditarchive.KeySet{signer.KeyID(): pub},
		source: &fakeExportSource{events: events},
		runs:   newFakeArchiveRuns(),
		lock:   &fakeArchiveLock{},
		store:  &fakeObjectStore{},
		policy: &fakeArchivePolicies{enabled: true, bucket: archiveBucket},
		now:    archiveNow,
	}
}

func (h *archiveHarness) archiver(cfg ArchiverConfig) *Archiver {
	cfg.Now = func() time.Time { return h.now }
	return NewArchiver(h.source, h.runs, h.lock, h.store, h.signer, h.policy, cfg)
}

func archiveEvent(n int, recordedAt time.Time) auditchrepo.Event {
	return auditchrepo.Event{
		ID:             fmt.Sprintf("%026d", n),
		ProjectID:      archiveProject,
		OccurredAt:     recordedAt.Add(-time.Second),
		RecordedAt:     recordedAt,
		ActorType:      "user",
		ActorID:        "user-1",
		Action:         "iam.rolebindings.create",
		ResourceType:   "role_binding",
		ResourceID:     "rb-1",
		Outcome:        "success",
		RetentionClass: "90d",
		SourceService:  "iam-admin",
		TraceID:        "trace-1",
		RequestID:      "req-1",
		Metadata:       `{"k":"v"}`,
	}
}

func lineIDs(lines []map[string]any) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i], _ = l["id"].(string)
	}
	return out
}

func TestArchiver_ExportsEventsUpToNowMinusMarginAsNDJSON(t *testing.T) {
	// Arrange: two events inside the window, one inside the 10-minute margin.
	h := newArchiveHarness(
		archiveEvent(1, archiveNow.Add(-60*time.Minute)),
		archiveEvent(2, archiveNow.Add(-11*time.Minute)),
		archiveEvent(3, archiveNow.Add(-5*time.Minute)),
	)

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	wantWatermark := archiveNow.Add(-10 * time.Minute)
	if !res.Watermark.Equal(wantWatermark) || res.Events != 2 {
		t.Fatalf("result = %+v, want watermark %v and 2 events", res, wantWatermark)
	}
	if got := lineIDs(h.store.lines(t)); len(got) != 2 || got[0] != fmt.Sprintf("%026d", 1) || got[1] != fmt.Sprintf("%026d", 2) {
		t.Fatalf("exported ids = %v, want events 1 and 2 in recorded order", got)
	}
	if got := h.runs.statuses(); len(got) != 1 || got[0] != "succeeded" {
		t.Fatalf("run statuses = %v, want one succeeded run", got)
	}
	if !h.runs.runs[0].Watermark.Equal(wantWatermark) {
		t.Fatalf("run watermark = %v, want %v", h.runs.runs[0].Watermark, wantWatermark)
	}
}

func TestArchiver_WritesToTheProjectBucketUnderADatedPrefix(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))

	// Act
	if _, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}

	// Assert
	if len(h.store.dataPuts()) != 1 {
		t.Fatalf("data puts = %d, want 1", len(h.store.dataPuts()))
	}
	put := h.store.dataPuts()[0]
	if put.project != archiveProject || put.bucket != archiveBucket {
		t.Fatalf("put target = (%s, %s), want (%s, %s)", put.project, put.bucket, archiveProject, archiveBucket)
	}
	if !strings.HasPrefix(put.key, "audit/2026/10/") || !strings.HasSuffix(put.key, ".ndjson") || !strings.Contains(put.key, "run-01") {
		t.Fatalf("key = %q, want audit/2026/10/…run-01….ndjson", put.key)
	}
}

func TestArchiver_EachLineCarriesEveryEventField(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))

	// Act
	if _, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}

	// Assert
	lines := h.store.lines(t)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	want := map[string]any{
		"id": fmt.Sprintf("%026d", 1), "project_id": archiveProject,
		"occurred_at": "2026-10-07T10:59:59Z", "recorded_at": "2026-10-07T11:00:00Z",
		"actor_type": "user", "actor_id": "user-1", "action": "iam.rolebindings.create",
		"resource_type": "role_binding", "resource_id": "rb-1", "outcome": "success",
		"retention_class": "90d", "source_service": "iam-admin", "trace_id": "trace-1",
		"request_id": "req-1", "metadata": `{"k":"v"}`,
	}
	for k, v := range want {
		if lines[0][k] != v {
			t.Errorf("field %s = %v, want %v", k, lines[0][k], v)
		}
	}
	if len(lines[0]) != len(want) {
		t.Errorf("line has %d fields, want exactly %d: %v", len(lines[0]), len(want), lines[0])
	}
}

func TestArchiver_NextRunPicksUpWhereTheLastStoppedWithoutGapOrOverlap(t *testing.T) {
	// Arrange: event 2 is recorded inside the first run's margin.
	h := newArchiveHarness(
		archiveEvent(1, archiveNow.Add(-time.Hour)),
		archiveEvent(2, archiveNow.Add(-5*time.Minute)),
	)
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("first run: %v", err)
	}
	first := lineIDs(h.store.lines(t))

	// Act: 20 minutes later the margin has moved past event 2.
	h.now = archiveNow.Add(20 * time.Minute)
	h.store.puts = nil
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("second run: %v", err)
	}
	second := lineIDs(h.store.lines(t))

	// Assert: the late-committed, early-recorded row is not lost, nor repeated.
	if len(first) != 1 || first[0] != fmt.Sprintf("%026d", 1) {
		t.Fatalf("first run exported %v, want only event 1", first)
	}
	if len(second) != 1 || second[0] != fmt.Sprintf("%026d", 2) {
		t.Fatalf("second run exported %v, want only event 2", second)
	}
	if got := h.source.filters[len(h.source.filters)-1].After; !got.Equal(archiveNow.Add(-10 * time.Minute)) {
		t.Fatalf("second run After = %v, want the first run's watermark", got)
	}
}

func TestArchiver_AStorageFailureFailsTheRunAndKeepsTheWatermark(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.store.fails = true
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})

	// Act
	_, err := a.ArchiveProject(context.Background(), archiveProject)
	failedStatuses := h.runs.statuses()
	_, hasWatermark, _ := h.runs.LatestSucceeded(context.Background(), archiveProject)

	h.store.fails = false
	_, retryErr := a.ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err == nil {
		t.Fatal("ArchiveProject succeeded despite the storage failure")
	}
	if len(failedStatuses) != 1 || failedStatuses[0] != "failed" || hasWatermark {
		t.Fatalf("after failure: statuses = %v, hasWatermark = %v, want one failed run and no watermark", failedStatuses, hasWatermark)
	}
	if !strings.Contains(h.runs.errors["run-01"], "storage unreachable") {
		t.Fatalf("recorded error = %q, want it to carry the cause", h.runs.errors["run-01"])
	}
	if retryErr != nil {
		t.Fatalf("retry: %v", retryErr)
	}
	if got := lineIDs(h.store.lines(t)); len(got) != 1 {
		t.Fatalf("retry exported %v, want the event the failed run did not deliver", got)
	}
}

func TestArchiver_SplitsALargeRunIntoBoundedObjectsInOrder(t *testing.T) {
	// Arrange
	var events []auditchrepo.Event
	for i := 1; i <= 5; i++ {
		events = append(events, archiveEvent(i, archiveNow.Add(-time.Duration(60-i)*time.Minute)))
	}
	h := newArchiveHarness(events...)

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute, MaxEventsPerObject: 2, PageSize: 2}).
		ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if got := h.store.keys(); len(got) != 3 || len(res.Objects) != 3 {
		t.Fatalf("keys = %v, want 3 objects of at most 2 events", got)
	}
	if got := lineIDs(h.store.lines(t)); len(got) != 5 {
		t.Fatalf("exported %d events, want all 5 across the objects", len(got))
	}
}

func TestArchiver_AnEmptyWindowStillAdvancesTheWatermark(t *testing.T) {
	// Arrange: pruning needs a watermark past a quiet project's partitions.
	h := newArchiveHarness()

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if res.Events != 0 || len(h.store.dataPuts()) != 0 {
		t.Fatalf("exported %d events in %d objects, want none", res.Events, len(h.store.dataPuts()))
	}
	if got, ok, _ := h.runs.LatestSucceeded(context.Background(), archiveProject); !ok || !got.Watermark.Equal(archiveNow.Add(-10*time.Minute)) {
		t.Fatalf("watermark = (%v, %v), want it advanced to now - margin", got, ok)
	}
	if err := auditarchive.VerifyChain(h.store.chain(t, archiveBucket), h.keys, h.store.hasher(archiveBucket)); err != nil {
		t.Fatalf("the empty window's manifest does not verify: %v", err)
	}
}

func TestArchiver_SkipsWhenNothingHasPassedTheMarginSinceTheLastRun(t *testing.T) {
	// Arrange
	h := newArchiveHarness()
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("first run: %v", err)
	}

	// Act
	res, err := a.ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !res.Skipped || len(h.runs.runs) != 1 {
		t.Fatalf("result = %+v with %d runs, want a skip without a new run", res, len(h.runs.runs))
	}
}

func TestArchiver_ReportsBusyWhenAnotherJobHoldsTheProjectLock(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.lock.held = true

	// Act
	_, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if !errors.Is(err, ErrArchiveBusy) {
		t.Fatalf("err = %v, want ErrArchiveBusy", err)
	}
	if len(h.runs.runs) != 0 || len(h.store.puts) != 0 {
		t.Fatal("a busy project must not start a run or write objects")
	}
}

func TestArchiver_RequiresAProject(t *testing.T) {
	// Arrange
	a := newArchiveHarness().archiver(ArchiverConfig{})

	// Act
	_, err := a.ArchiveProject(context.Background(), "")

	// Assert
	if err == nil {
		t.Fatal("empty project accepted")
	}
}

func TestArchiver_ReadsTheBucketFromTheCurrentPolicyUnderTheLock(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.policy.set(true, "bucket-from-policy")

	// Act
	_, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if got := h.store.dataPuts(); len(got) != 1 || got[0].bucket != "bucket-from-policy" {
		t.Fatalf("puts = %+v, want one into the policy's bucket", got)
	}
}

func TestArchiver_SkipsAProjectWhoseArchiveHasBeenDisabled(t *testing.T) {
	// Arrange: the job listed the project while it was on; it was turned off (or the project deleted) since.
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.policy.set(false, "")

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if !res.Skipped || res.SkipReason == "" {
		t.Fatalf("result = %+v, want a skip with a reason", res)
	}
	if len(h.runs.runs) != 0 || len(h.store.puts) != 0 {
		t.Fatal("a project with archive off must not start a run or write to a bucket")
	}
}

func TestArchiver_RefusesAnEnabledPolicyWithoutABucket(t *testing.T) {
	// Arrange
	h := newArchiveHarness()
	h.policy.set(true, "")

	// Act
	_, err := h.archiver(ArchiverConfig{}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err == nil || len(h.runs.runs) != 0 {
		t.Fatalf("err = %v with %d runs, want an error and no run", err, len(h.runs.runs))
	}
}

func TestArchiver_APolicyReadFailureStopsBeforeAnyRun(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.policy.err = errors.New("postgres down")

	// Act
	_, err := h.archiver(ArchiverConfig{}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err == nil || len(h.runs.runs) != 0 || len(h.store.puts) != 0 {
		t.Fatalf("err = %v, runs = %d, puts = %d, want an error and nothing written", err, len(h.runs.runs), len(h.store.puts))
	}
}

func TestArchiver_WritesASignedManifestListingEveryObject(t *testing.T) {
	// Arrange
	var events []auditchrepo.Event
	for i := 1; i <= 3; i++ {
		events = append(events, archiveEvent(i, archiveNow.Add(-time.Duration(60-i)*time.Minute)))
	}
	h := newArchiveHarness(events...)

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute, MaxEventsPerObject: 2, PageSize: 2}).
		ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	chain := h.store.chain(t, archiveBucket)
	if len(chain) != 1 {
		t.Fatalf("manifests = %d, want 1", len(chain))
	}
	m, err := chain[0].Decode()
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if m.ProjectID != archiveProject || m.RunID != res.RunID || m.Events != 3 || len(m.Objects) != 2 || !m.Watermark.Equal(res.Watermark) {
		t.Fatalf("manifest = %+v, want project/run/watermark of the run, 3 events in 2 objects", m)
	}
	if m.PreviousManifestSHA256 != "" || !m.After.IsZero() {
		t.Fatalf("first manifest = %+v, want it to start a chain", m)
	}
	if err := auditarchive.VerifyChain(chain, h.keys, h.store.hasher(archiveBucket)); err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
}

func TestArchiver_ManifestsOfSuccessiveRunsFormAnUnbrokenChain(t *testing.T) {
	// Arrange
	h := newArchiveHarness(
		archiveEvent(1, archiveNow.Add(-time.Hour)),
		archiveEvent(2, archiveNow.Add(-5*time.Minute)),
		archiveEvent(3, archiveNow.Add(25*time.Minute)),
	)
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})

	// Act: three runs, an hour-ish apart.
	for _, offset := range []time.Duration{0, 20 * time.Minute, 60 * time.Minute} {
		h.now = archiveNow.Add(offset)
		if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
			t.Fatalf("run at +%v: %v", offset, err)
		}
	}

	// Assert
	chain := h.store.chain(t, archiveBucket)
	if len(chain) != 3 {
		t.Fatalf("manifests = %d, want 3", len(chain))
	}
	if err := auditarchive.VerifyChain(chain, h.keys, h.store.hasher(archiveBucket)); err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	total := 0
	for _, sm := range chain {
		m, _ := sm.Decode()
		total += m.Events
	}
	if total != 3 {
		t.Fatalf("the chain accounts for %d events, want all 3 exactly once", total)
	}
}

func TestArchiver_SuccessRecordsTheManifestHashForTheNextRunToLinkTo(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))

	// Act
	res, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	chain := h.store.chain(t, archiveBucket)
	if got := h.runs.hashes[res.RunID]; got == "" || got != chain[0].Hash() {
		t.Fatalf("recorded hash = %q, want the stored manifest's %q", got, chain[0].Hash())
	}
}

func TestArchiver_ChangingTheBucketStartsANewChainThatNamesTheOldOne(t *testing.T) {
	// Arrange
	h := newArchiveHarness(
		archiveEvent(1, archiveNow.Add(-time.Hour)),
		archiveEvent(2, archiveNow.Add(25*time.Minute)),
	)
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})
	h.policy.set(true, "bucket-old")
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("first run: %v", err)
	}
	oldChain := h.store.chain(t, "bucket-old")

	// Act
	h.now = archiveNow.Add(60 * time.Minute)
	h.policy.set(true, "bucket-new")
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("second run: %v", err)
	}

	// Assert
	newChain := h.store.chain(t, "bucket-new")
	if len(newChain) != 1 {
		t.Fatalf("new bucket manifests = %d, want 1", len(newChain))
	}
	m, _ := newChain[0].Decode()
	if m.PreviousManifestSHA256 != "" {
		t.Fatalf("previous_manifest_sha256 = %q, want empty: a new bucket is a new chain", m.PreviousManifestSHA256)
	}
	if m.PreviousBucket != "bucket-old" || m.PreviousBucketManifestSHA256 != oldChain[0].Hash() {
		t.Fatalf("previous bucket = (%q, %q), want (bucket-old, %q)", m.PreviousBucket, m.PreviousBucketManifestSHA256, oldChain[0].Hash())
	}
	if err := auditarchive.VerifyChain(newChain, h.keys, h.store.hasher("bucket-new")); err != nil {
		t.Fatalf("the new bucket's chain does not verify on its own: %v", err)
	}
}

func TestArchiver_AFailureWritingTheManifestFailsTheRun(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.store.failKeySuffix = "-manifest.json"

	// Act
	_, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err == nil {
		t.Fatal("ArchiveProject succeeded without a manifest")
	}
	if got := h.runs.statuses(); len(got) != 1 || got[0] != "failed" {
		t.Fatalf("run statuses = %v, want one failed run: an unsigned batch must not advance the watermark", got)
	}
}

func keyObjectKey(s *auditarchive.Ed25519Signer) string { return "audit/keys/" + s.KeyID() + ".pem" }

func TestArchiver_PublishesTheSigningPublicKeyBesideTheFirstManifest(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))

	// Act
	if _, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}

	// Assert: a tenant can verify with only what the bucket holds.
	copies := h.store.keyCopies(archiveBucket)
	data, ok := copies[keyObjectKey(h.signer)]
	if !ok || len(copies) != 1 {
		t.Fatalf("key copies = %v, want exactly %s", copies, keyObjectKey(h.signer))
	}
	pub, err := auditarchive.ParsePublicKeyPEM(data)
	if err != nil {
		t.Fatalf("the published key does not parse: %v", err)
	}
	keys := auditarchive.KeySet{auditarchive.KeyIDFor(pub): pub}
	if err := auditarchive.VerifyChain(h.store.chain(t, archiveBucket), keys, h.store.hasher(archiveBucket)); err != nil {
		t.Fatalf("the chain does not verify against the key copy in the bucket: %v", err)
	}
}

func TestArchiver_DoesNotRepublishAKeyThatIsAlreadyInTheBucket(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})
	for _, offset := range []time.Duration{0, 30 * time.Minute, 60 * time.Minute} {
		h.now = archiveNow.Add(offset)

		// Act
		if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
			t.Fatalf("run at +%v: %v", offset, err)
		}
	}

	// Assert
	if n := h.store.putCount(archiveBucket, keyObjectKey(h.signer)); n != 1 {
		t.Fatalf("key written %d times over three runs, want once", n)
	}
}

func TestArchiver_PublishesTheKeyIntoANewBucketWhenTheBucketChanges(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	a := h.archiver(ArchiverConfig{Margin: 10 * time.Minute})
	h.policy.set(true, "bucket-old")
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("first run: %v", err)
	}

	// Act
	h.now = archiveNow.Add(time.Hour)
	h.policy.set(true, "bucket-new")
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("second run: %v", err)
	}

	// Assert
	for _, bucket := range []string{"bucket-old", "bucket-new"} {
		if _, ok := h.store.keyCopies(bucket)[keyObjectKey(h.signer)]; !ok {
			t.Fatalf("bucket %s has no copy of the signing key", bucket)
		}
	}
}

func TestArchiver_PublishesANewKeyAfterRotationAndTheOldOneStaysVerifiable(t *testing.T) {
	// Arrange
	h := newArchiveHarness(
		archiveEvent(1, archiveNow.Add(-time.Hour)),
		archiveEvent(2, archiveNow.Add(25*time.Minute)),
	)
	if _, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("first run: %v", err)
	}
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	rotated := auditarchive.NewEd25519Signer(priv2)
	h.now = archiveNow.Add(time.Hour)

	// Act
	a := NewArchiver(h.source, h.runs, h.lock, h.store, rotated, h.policy, ArchiverConfig{Margin: 10 * time.Minute, Now: func() time.Time { return h.now }})
	if _, err := a.ArchiveProject(context.Background(), archiveProject); err != nil {
		t.Fatalf("run with the rotated key: %v", err)
	}

	// Assert
	copies := h.store.keyCopies(archiveBucket)
	if _, ok := copies[keyObjectKey(h.signer)]; !ok {
		t.Fatal("the old key's copy disappeared; old manifests could no longer be verified")
	}
	if _, ok := copies[keyObjectKey(rotated)]; !ok {
		t.Fatal("the rotated key was not published")
	}
	keys := auditarchive.KeySet{h.signer.KeyID(): h.signer.PublicKey(), rotated.KeyID(): pub2}
	if err := auditarchive.VerifyChain(h.store.chain(t, archiveBucket), keys, h.store.hasher(archiveBucket)); err != nil {
		t.Fatalf("a chain across the rotation does not verify with both keys: %v", err)
	}
}

func TestArchiver_AFailureWritingTheKeyFailsTheRun(t *testing.T) {
	// Arrange
	h := newArchiveHarness(archiveEvent(1, archiveNow.Add(-time.Hour)))
	h.store.failKeySuffix = ".pem"

	// Act
	_, err := h.archiver(ArchiverConfig{Margin: 10 * time.Minute}).ArchiveProject(context.Background(), archiveProject)

	// Assert
	if err == nil {
		t.Fatal("ArchiveProject succeeded although the verifying key could not be published")
	}
	if got := h.runs.statuses(); len(got) != 1 || got[0] != "failed" {
		t.Fatalf("run statuses = %v, want one failed run", got)
	}
}
