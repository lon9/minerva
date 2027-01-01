// Package auditarchive defines the signed manifest that accompanies each batch
// of audit events archived to a tenant's bucket, and the chain verification a
// tenant runs to check what was exported (audit-log-design.md 4.5節, ADR-0044
// "Tamper Resistance").
//
// Each run writes data objects, then a manifest listing their SHA-256 and event
// counts, the run's watermark, and the SHA-256 of the previous run's manifest,
// plus a detached Ed25519 signature over the manifest bytes. VerifyChain walks
// that chain and detects a replaced, removed, reordered or forged batch among
// what was exported. It cannot detect that the newest batches were never
// written or were dropped from the end: only a head obtained out of band can.
package auditarchive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ManifestVersion is the manifest format version.
const ManifestVersion = 1

var (
	// ErrObjectMissing is what an ObjectHasher returns for an object that is not
	// in the bucket.
	ErrObjectMissing = errors.New("auditarchive: object missing")
	// ErrEmptyChain is returned by VerifyChain for no manifests.
	ErrEmptyChain = errors.New("auditarchive: empty chain")
)

// Object is one data object a manifest vouches for.
type Object struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
	Events int    `json:"events"`
}

// Manifest describes one archive run: the recorded_at range (After,
// Watermark] it exported and the objects holding it.
type Manifest struct {
	ProjectID string
	RunID     string
	// After is the previous run's watermark; zero for the first run.
	After     time.Time
	Watermark time.Time
	Objects   []Object
	// Events is the total across Objects.
	Events int
	// PreviousManifestSHA256 is the hex SHA-256 of the previous manifest's
	// bytes in this bucket; empty when this manifest starts a chain.
	PreviousManifestSHA256 string
	// PreviousBucket and PreviousBucketManifestSHA256 are set on the first
	// manifest after the archive bucket was changed: they name the old
	// bucket and the hash of its final manifest (4.5節).
	PreviousBucket               string
	PreviousBucketManifestSHA256 string
	// KeyID identifies the signing key; Sign sets it.
	KeyID string
}

// wireManifest is the stored JSON. Field order is fixed, so equal manifests
// marshal to equal bytes; the signature covers those bytes as stored.
type wireManifest struct {
	Version                      int      `json:"version"`
	ProjectID                    string   `json:"project_id"`
	RunID                        string   `json:"run_id"`
	After                        string   `json:"after,omitempty"`
	Watermark                    string   `json:"watermark"`
	Objects                      []Object `json:"objects"`
	Events                       int      `json:"events"`
	PreviousManifestSHA256       string   `json:"previous_manifest_sha256"`
	PreviousBucket               string   `json:"previous_bucket,omitempty"`
	PreviousBucketManifestSHA256 string   `json:"previous_bucket_manifest_sha256,omitempty"`
	KeyID                        string   `json:"key_id"`
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(field, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("auditarchive: manifest %s %q: %w", field, s, err)
	}
	return t.UTC(), nil
}

// Marshal returns the manifest's stored bytes.
func (m Manifest) Marshal() ([]byte, error) {
	objects := m.Objects
	if objects == nil {
		objects = []Object{}
	}
	return json.Marshal(wireManifest{
		Version:                      ManifestVersion,
		ProjectID:                    m.ProjectID,
		RunID:                        m.RunID,
		After:                        formatTime(m.After),
		Watermark:                    formatTime(m.Watermark),
		Objects:                      objects,
		Events:                       m.Events,
		PreviousManifestSHA256:       m.PreviousManifestSHA256,
		PreviousBucket:               m.PreviousBucket,
		PreviousBucketManifestSHA256: m.PreviousBucketManifestSHA256,
		KeyID:                        m.KeyID,
	})
}

// ParseManifest decodes stored manifest bytes.
func ParseManifest(raw []byte) (Manifest, error) {
	var w wireManifest
	if err := json.Unmarshal(raw, &w); err != nil {
		return Manifest{}, fmt.Errorf("auditarchive: decode manifest: %w", err)
	}
	if w.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("auditarchive: unsupported manifest version %d", w.Version)
	}
	after, err := parseTime("after", w.After)
	if err != nil {
		return Manifest{}, err
	}
	watermark, err := parseTime("watermark", w.Watermark)
	if err != nil {
		return Manifest{}, err
	}
	if watermark.IsZero() {
		return Manifest{}, errors.New("auditarchive: manifest has no watermark")
	}
	return Manifest{
		ProjectID: w.ProjectID, RunID: w.RunID, After: after, Watermark: watermark,
		Objects: w.Objects, Events: w.Events,
		PreviousManifestSHA256:       w.PreviousManifestSHA256,
		PreviousBucket:               w.PreviousBucket,
		PreviousBucketManifestSHA256: w.PreviousBucketManifestSHA256,
		KeyID:                        w.KeyID,
	}, nil
}

// SignedManifest is a manifest exactly as stored, with its detached signature.
// Raw is what is hashed and signed; it is never re-marshalled.
type SignedManifest struct {
	Raw       []byte
	Signature []byte
}

// Hash is the hex SHA-256 of the stored manifest bytes: the value the next
// manifest records as its predecessor.
func (s SignedManifest) Hash() string { return HashHex(s.Raw) }

// Decode parses Raw.
func (s SignedManifest) Decode() (Manifest, error) { return ParseManifest(s.Raw) }

// Signer signs manifest bytes. The implementation sits behind this interface so
// the key can later move to a KMS service without touching the archiver.
type Signer interface {
	// KeyID identifies the public key that verifies this signer's signatures.
	KeyID() string
	Sign(message []byte) ([]byte, error)
	// PublicKeyPEM is the verifying key in PKIX PEM, published to the bucket so
	// a tenant can check signatures with what the bucket holds.
	PublicKeyPEM() ([]byte, error)
}

// Sign stamps m with the signer's key id, marshals it and signs the bytes.
func Sign(m Manifest, s Signer) (SignedManifest, error) {
	m.KeyID = s.KeyID()
	raw, err := m.Marshal()
	if err != nil {
		return SignedManifest{}, fmt.Errorf("auditarchive: marshal manifest: %w", err)
	}
	sig, err := s.Sign(raw)
	if err != nil {
		return SignedManifest{}, fmt.Errorf("auditarchive: sign manifest: %w", err)
	}
	return SignedManifest{Raw: raw, Signature: sig}, nil
}

// HashHex returns the hex SHA-256 of data, the encoding Object.SHA256 uses.
func HashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
