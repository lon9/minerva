package auditarchive_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditarchive"
)

func newSigner(t *testing.T) (*auditarchive.Ed25519Signer, auditarchive.KeySet) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	s := auditarchive.NewEd25519Signer(priv)
	return s, auditarchive.KeySet{s.KeyID(): pub}
}

var t0 = time.Date(2026, 10, 7, 11, 0, 0, 0, time.UTC)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// chainObjects is the object store the verifier reads back: key -> content.
type chainObjects map[string]string

func (o chainObjects) hash(key string) (string, error) {
	c, ok := o[key]
	if !ok {
		return "", auditarchive.ErrObjectMissing
	}
	return sha(c), nil
}

// buildChain signs n consecutive manifests, one object each, linked by hash
// and by watermark. It returns the chain and the objects it refers to.
func buildChain(t *testing.T, s *auditarchive.Ed25519Signer, n int) ([]auditarchive.SignedManifest, chainObjects) {
	t.Helper()
	objs := chainObjects{}
	var chain []auditarchive.SignedManifest
	prevHash, prevWatermark := "", time.Time{}
	for i := 1; i <= n; i++ {
		key := "audit/2026/10/run-" + string(rune('0'+i)) + "-0001.ndjson"
		objs[key] = "line-" + string(rune('0'+i)) + "\n"
		m := auditarchive.Manifest{
			ProjectID: "proj-1", RunID: "run-" + string(rune('0'+i)),
			After: prevWatermark, Watermark: t0.Add(time.Duration(i) * time.Hour),
			Objects:                []auditarchive.Object{{Key: key, SHA256: sha(objs[key]), Events: 3}},
			Events:                 3,
			PreviousManifestSHA256: prevHash,
		}
		sm, err := auditarchive.Sign(m, s)
		if err != nil {
			t.Fatalf("sign manifest %d: %v", i, err)
		}
		chain = append(chain, sm)
		prevHash, prevWatermark = sm.Hash(), m.Watermark
	}
	return chain, objs
}

func TestVerifyChain_AcceptsAnUnbrokenSignedChain(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 3)

	// Act
	err := auditarchive.VerifyChain(chain, keys, objs.hash)

	// Assert
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
}

func TestVerifyChain_RejectsATamperedManifest(t *testing.T) {
	// Arrange: the stored bytes change after signing.
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	chain[1].Raw = []byte(strings.Replace(string(chain[1].Raw), `"events":3`, `"events":4`, 1))

	// Act
	err := auditarchive.VerifyChain(chain, keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a manifest altered after signing was accepted")
	}
}

func TestVerifyChain_RejectsAManifestSignedByAnUnknownKey(t *testing.T) {
	// Arrange
	s, _ := newSigner(t)
	_, otherKeys := newSigner(t)
	chain, objs := buildChain(t, s, 1)

	// Act
	err := auditarchive.VerifyChain(chain, otherKeys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a manifest signed by a key outside the key set was accepted")
	}
}

func TestVerifyChain_DetectsAMissingManifestInTheMiddle(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 3)
	withGap := []auditarchive.SignedManifest{chain[0], chain[2]}

	// Act
	err := auditarchive.VerifyChain(withGap, keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a chain with a manifest removed from the middle was accepted")
	}
}

func TestVerifyChain_DetectsAReorderedChain(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	swapped := []auditarchive.SignedManifest{chain[1], chain[0]}

	// Act
	err := auditarchive.VerifyChain(swapped, keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a reordered chain was accepted")
	}
}

func TestVerifyChain_DetectsAReplacedDataObject(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	for k := range objs {
		objs[k] = "forged\n"
		break
	}

	// Act
	err := auditarchive.VerifyChain(chain, keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a data object whose content no longer matches the manifest was accepted")
	}
}

func TestVerifyChain_DetectsADeletedDataObject(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 2)
	for k := range objs {
		delete(objs, k)
		break
	}

	// Act
	err := auditarchive.VerifyChain(chain, keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a chain with a deleted data object was accepted")
	}
}

func TestVerifyChain_DetectsAWatermarkGapBetweenManifests(t *testing.T) {
	// Arrange: manifest 2 claims to start later than manifest 1 ended, i.e. a
	// time range nobody exported.
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 1)
	first, err := chain[0].Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	gap := auditarchive.Manifest{
		ProjectID: "proj-1", RunID: "run-gap",
		After: first.Watermark.Add(30 * time.Minute), Watermark: first.Watermark.Add(time.Hour),
		PreviousManifestSHA256: chain[0].Hash(),
	}
	second, err := auditarchive.Sign(gap, s)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	// Act
	verr := auditarchive.VerifyChain([]auditarchive.SignedManifest{chain[0], second}, keys, objs.hash)

	// Assert
	if verr == nil {
		t.Fatal("a chain with an unexported time gap was accepted")
	}
}

func TestVerifyChain_RequiresTheFirstManifestToStartANewChain(t *testing.T) {
	// Arrange: the chain does not begin at the start (its first link points at an unseen manifest).
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 3)

	// Act
	err := auditarchive.VerifyChain(chain[1:], keys, objs.hash)

	// Assert
	if err == nil {
		t.Fatal("a chain whose first manifest links to an unseen predecessor was accepted")
	}
}

func TestVerifyChain_RejectsAChainMixingProjects(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	chain, objs := buildChain(t, s, 1)
	other := auditarchive.Manifest{
		ProjectID: "proj-2", RunID: "run-x", After: t0.Add(time.Hour), Watermark: t0.Add(2 * time.Hour),
		PreviousManifestSHA256: chain[0].Hash(),
	}
	second, err := auditarchive.Sign(other, s)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	// Act
	verr := auditarchive.VerifyChain([]auditarchive.SignedManifest{chain[0], second}, keys, objs.hash)

	// Assert
	if verr == nil {
		t.Fatal("a chain spanning two projects was accepted")
	}
}

func TestVerifyChain_RejectsAnEventCountThatDisagreesWithTheObjects(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)
	m := auditarchive.Manifest{
		ProjectID: "proj-1", RunID: "run-1", Watermark: t0,
		Objects: []auditarchive.Object{{Key: "k", SHA256: sha("x"), Events: 2}},
		Events:  5,
	}
	sm, err := auditarchive.Sign(m, s)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	// Act
	verr := auditarchive.VerifyChain([]auditarchive.SignedManifest{sm}, keys, chainObjects{"k": "x"}.hash)

	// Assert
	if verr == nil {
		t.Fatal("a manifest whose total disagrees with its objects was accepted")
	}
}

func TestSign_StampsTheKeyIDDerivedFromThePublicKey(t *testing.T) {
	// Arrange
	s, keys := newSigner(t)

	// Act
	sm, err := auditarchive.Sign(auditarchive.Manifest{ProjectID: "p", RunID: "r", Watermark: t0}, s)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	m, err := sm.Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	// Assert
	if m.KeyID != s.KeyID() || m.KeyID == "" {
		t.Fatalf("key_id = %q, want the signer's %q", m.KeyID, s.KeyID())
	}
	for id, pub := range keys {
		if auditarchive.KeyIDFor(pub) != id {
			t.Fatalf("KeyIDFor(pub) = %q, want %q: the id must depend only on the public key", auditarchive.KeyIDFor(pub), id)
		}
	}
}

func TestEd25519Signer_RoundTripsThroughPEM(t *testing.T) {
	// Arrange
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	original := auditarchive.NewEd25519Signer(priv)
	privPEM, err := auditarchive.MarshalPrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("marshal private: %v", err)
	}
	pubPEM, err := auditarchive.MarshalPublicKeyPEM(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("marshal public: %v", err)
	}

	// Act
	loaded, err := auditarchive.ParseSignerPEM(privPEM)
	if err != nil {
		t.Fatalf("parse signer: %v", err)
	}
	pub, err := auditarchive.ParsePublicKeyPEM(pubPEM)
	if err != nil {
		t.Fatalf("parse public: %v", err)
	}
	sm, err := auditarchive.Sign(auditarchive.Manifest{ProjectID: "p", RunID: "r", Watermark: t0}, loaded)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	// Assert
	if loaded.KeyID() != original.KeyID() {
		t.Fatalf("key id changed across PEM: %q vs %q", loaded.KeyID(), original.KeyID())
	}
	keys := auditarchive.KeySet{auditarchive.KeyIDFor(pub): pub}
	if err := auditarchive.VerifyChain([]auditarchive.SignedManifest{sm}, keys, chainObjects{}.hash); err != nil {
		t.Fatalf("a signature made with the loaded key does not verify against the published public key: %v", err)
	}
}

func TestParseSignerPEM_RejectsGarbageAndWrongKeyTypes(t *testing.T) {
	// Act / Assert
	if _, err := auditarchive.ParseSignerPEM([]byte("not pem")); err == nil {
		t.Fatal("garbage accepted as a private key")
	}
	if _, err := auditarchive.ParsePublicKeyPEM([]byte("not pem")); err == nil {
		t.Fatal("garbage accepted as a public key")
	}
}

func TestVerifyChain_RejectsAnEmptyChainInsteadOfReportingSuccess(t *testing.T) {
	// Arrange
	_, keys := newSigner(t)

	// Act
	err := auditarchive.VerifyChain(nil, keys, chainObjects{}.hash)

	// Assert
	if err == nil {
		t.Fatal("an empty chain verified: there is nothing to vouch for")
	}
}

func TestParsePublicKeysPEM_ReadsEveryKeyOfABundleInOrderWithDerivedIDs(t *testing.T) {
	// Arrange: a retired key followed by the current one, as an operator would keep the bundle.
	var bundle []byte
	var want []string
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
		want = append(want, auditarchive.KeyIDFor(pub))
	}

	// Act
	keys, err := auditarchive.ParsePublicKeysPEM(bundle)

	// Assert
	if err != nil {
		t.Fatalf("ParsePublicKeysPEM: %v", err)
	}
	if len(keys) != 2 || keys[0].KeyID != want[0] || keys[1].KeyID != want[1] {
		t.Fatalf("keys = %+v, want ids %v in file order", keys, want)
	}
	for _, k := range keys {
		if parsed, err := auditarchive.ParsePublicKeyPEM(k.PEM); err != nil || auditarchive.KeyIDFor(parsed) != k.KeyID {
			t.Fatalf("PEM of %s does not round-trip to the same key: %v", k.KeyID, err)
		}
	}
}

func TestParsePublicKeysPEM_RejectsAnEmptyBundleAndAnythingButPublicKeys(t *testing.T) {
	// Arrange
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	privPEM, err := auditarchive.MarshalPrivateKeyPEM(priv)
	if err != nil {
		t.Fatalf("marshal private: %v", err)
	}

	// Act / Assert
	if _, err := auditarchive.ParsePublicKeysPEM(nil); err == nil {
		t.Fatal("an empty bundle was accepted: nothing could be verified")
	}
	if _, err := auditarchive.ParsePublicKeysPEM([]byte("garbage")); err == nil {
		t.Fatal("garbage was accepted as a bundle")
	}
	if _, err := auditarchive.ParsePublicKeysPEM(privPEM); err == nil {
		t.Fatal("a private key in the bundle was accepted: it must never be served")
	}
}
