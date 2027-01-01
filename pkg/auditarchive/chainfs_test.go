package auditarchive_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lon9/minerva/pkg/auditarchive"
)

// syncedBucket lays a chain out the way the archive writes it and a tenant syncs
// it: data objects, then <run>-manifest.json and its .sig beside them.
func syncedBucket(chain []auditarchive.SignedManifest, objs chainObjects) fstest.MapFS {
	fsys := fstest.MapFS{}
	for key, content := range objs {
		fsys[key] = &fstest.MapFile{Data: []byte(content)}
	}
	for _, sm := range chain {
		m, _ := sm.Decode()
		path := "audit/2026/10/" + m.RunID + "-manifest.json"
		fsys[path] = &fstest.MapFile{Data: sm.Raw}
		fsys[path+".sig"] = &fstest.MapFile{Data: sm.Signature}
	}
	return fsys
}

func TestVerifyFS_AcceptsASyncedBucketAndCountsTheChain(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 3)

	// Act
	report, err := auditarchive.VerifyFS(syncedBucket(chain, objs), keys)

	// Assert
	if err != nil {
		t.Fatalf("VerifyFS: %v", err)
	}
	if report.Manifests != 3 || report.Events != 9 || len(report.Orphans) != 0 {
		t.Fatalf("report = %+v, want 3 manifests, 9 events and no orphans", report)
	}
}

func TestVerifyFS_IgnoresAFailedRunsManifestThatForksTheChain(t *testing.T) {
	// Arrange: run 2 wrote its manifest, then failed before being recorded; the retry (run 3)
	// re-exports the same range and links to run 1, not to run 2.
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 1)
	first, _ := chain[0].Decode()
	mk := func(runID string, watermark time.Time, key string) auditarchive.SignedManifest {
		objs[key] = "events of " + runID + "\n"
		sm, err := auditarchive.Sign(auditarchive.Manifest{
			ProjectID: "proj-1", RunID: runID, After: first.Watermark, Watermark: watermark,
			Objects:                []auditarchive.Object{{Key: key, SHA256: sha(objs[key]), Events: 2}},
			Events:                 2,
			PreviousManifestSHA256: chain[0].Hash(),
		}, s)
		if err != nil {
			t.Fatalf("sign %s: %v", runID, err)
		}
		return sm
	}
	failed := mk("run-2", first.Watermark.Add(time.Hour), "audit/2026/10/run-2-0001.ndjson")
	retry := mk("run-3", first.Watermark.Add(2*time.Hour), "audit/2026/10/run-3-0001.ndjson")

	// Act
	report, err := auditarchive.VerifyFS(syncedBucket([]auditarchive.SignedManifest{chain[0], failed, retry}, objs), keys)

	// Assert
	if err != nil {
		t.Fatalf("VerifyFS: %v", err)
	}
	if report.Manifests != 2 || len(report.Orphans) != 1 || report.Orphans[0] != "audit/2026/10/run-2-manifest.json" {
		t.Fatalf("report = %+v, want the chain run-1 -> run-3 and run-2 reported as an orphan", report)
	}
}

func TestVerifyFS_DetectsAManifestRemovedFromTheMiddle(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 3)
	fsys := syncedBucket(chain, objs)
	delete(fsys, "audit/2026/10/run-2-manifest.json")
	delete(fsys, "audit/2026/10/run-2-manifest.json.sig")

	// Act
	_, err := auditarchive.VerifyFS(fsys, keys)

	// Assert
	if err == nil {
		t.Fatal("a bucket missing a manifest in the middle of the chain verified")
	}
}

func TestVerifyFS_DetectsAReplacedDataObject(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	fsys := syncedBucket(chain, objs)
	fsys["audit/2026/10/run-1-0001.ndjson"] = &fstest.MapFile{Data: []byte("forged\n")}

	// Act
	_, err := auditarchive.VerifyFS(fsys, keys)

	// Assert
	if err == nil {
		t.Fatal("a replaced data object verified")
	}
}

func TestVerifyFS_DetectsADeletedDataObject(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	fsys := syncedBucket(chain, objs)
	delete(fsys, "audit/2026/10/run-1-0001.ndjson")

	// Act
	_, err := auditarchive.VerifyFS(fsys, keys)

	// Assert
	if !errors.Is(err, auditarchive.ErrObjectMissing) {
		t.Fatalf("err = %v, want ErrObjectMissing", err)
	}
}

func TestVerifyFS_ANewestManifestWithoutASignatureIsReportedNotTrusted(t *testing.T) {
	// Arrange: the newest manifest has no .sig, as after a failed upload.
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	fsys := syncedBucket(chain, objs)
	delete(fsys, "audit/2026/10/run-2-manifest.json.sig")

	// Act
	report, err := auditarchive.VerifyFS(fsys, keys)

	// Assert: the chain ends at the last signed manifest, and the unsigned one is reported.
	if err != nil {
		t.Fatalf("VerifyFS: %v", err)
	}
	if report.Manifests != 1 || len(report.Orphans) != 1 {
		t.Fatalf("report = %+v, want the chain to end at run-1 with run-2 reported", report)
	}
}

func TestVerifyFS_RejectsABucketWithNoManifest(t *testing.T) {
	// Arrange
	_, keys := newSigner(t)

	// Act
	_, err := auditarchive.VerifyFS(fstest.MapFS{"audit/readme.txt": &fstest.MapFile{Data: []byte("x")}}, keys)

	// Assert
	if !errors.Is(err, auditarchive.ErrEmptyChain) {
		t.Fatalf("err = %v, want ErrEmptyChain", err)
	}
}

func TestVerifyFS_RejectsAManifestSignedByAKeyTheCallerDoesNotTrust(t *testing.T) {
	// Arrange
	s, _ := newSigner(t)
	_, otherKeys := newSigner(t)
	chain, objs := buildChain(t, s, 1)

	// Act
	_, err := auditarchive.VerifyFS(syncedBucket(chain, objs), otherKeys)

	// Assert
	if err == nil {
		t.Fatal("a manifest signed by an untrusted key verified")
	}
}

func TestBucketKeyCopies_ReadsEveryPublishedKeyAndFlagsOnesTheCallerDoesNotTrust(t *testing.T) {
	// Arrange: the bucket holds the platform's key and one nobody published.
	platform, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stray, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	fsys := fstest.MapFS{}
	for _, pub := range []ed25519.PublicKey{platform, stray} {
		block, err := auditarchive.MarshalPublicKeyPEM(pub)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		fsys["audit/keys/"+auditarchive.KeyIDFor(pub)+".pem"] = &fstest.MapFile{Data: block}
	}
	trusted := auditarchive.KeySet{auditarchive.KeyIDFor(platform): platform}

	// Act
	copies, err := auditarchive.BucketKeyCopies(fsys)
	untrusted := auditarchive.UntrustedKeyCopies(copies, trusted)

	// Assert
	if err != nil {
		t.Fatalf("BucketKeyCopies: %v", err)
	}
	if len(copies) != 2 {
		t.Fatalf("copies = %v, want both", copies)
	}
	if len(untrusted) != 1 || untrusted[0] != auditarchive.KeyIDFor(stray) {
		t.Fatalf("untrusted = %v, want only the key the platform did not publish", untrusted)
	}
}

func TestBucketKeyCopies_RejectsAFileWhoseNameDoesNotMatchItsKey(t *testing.T) {
	// Arrange: a key file renamed to look like another key.
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	block, err := auditarchive.MarshalPublicKeyPEM(pub)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	fsys := fstest.MapFS{"audit/keys/ed25519-0000000000000000.pem": &fstest.MapFile{Data: block}}

	// Act
	_, err = auditarchive.BucketKeyCopies(fsys)

	// Assert
	if err == nil {
		t.Fatal("a key file whose name differs from its derived id was accepted")
	}
}
