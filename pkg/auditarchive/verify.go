package auditarchive

import (
	"crypto/ed25519"
	"fmt"
)

// ObjectHasher returns the hex SHA-256 of the stored object at key, or
// ErrObjectMissing. The caller supplies it because only the caller can read
// the bucket.
type ObjectHasher func(key string) (sha256Hex string, err error)

// VerifyChain checks one bucket's manifests, oldest first, as a tenant would:
//
//   - every manifest is signed by a key in keys, over its stored bytes;
//   - all manifests are of one project;
//   - the first starts a chain (no predecessor) and every later one records the
//     hash of the one before it, so none was removed, reordered or replaced;
//   - each starts where the previous watermark ended, so no time range was
//     skipped, and the watermark moves forward;
//   - every listed object exists with the listed SHA-256, and the event totals add up.
//
// It reports the first violation. It cannot see manifests missing from the end
// of the chain.
func VerifyChain(chain []SignedManifest, keys KeySet, hasher ObjectHasher) error {
	if len(chain) == 0 {
		return ErrEmptyChain
	}
	var prev *Manifest
	prevHash := ""
	for i, sm := range chain {
		m, err := sm.Decode()
		if err != nil {
			return fmt.Errorf("manifest %d: %w", i, err)
		}
		if err := verifySignature(sm, m, keys); err != nil {
			return fmt.Errorf("manifest %d (run %s): %w", i, m.RunID, err)
		}
		if err := verifyLink(m, prev, prevHash); err != nil {
			return fmt.Errorf("manifest %d (run %s): %w", i, m.RunID, err)
		}
		if err := verifyObjects(m, hasher); err != nil {
			return fmt.Errorf("manifest %d (run %s): %w", i, m.RunID, err)
		}
		prev, prevHash = &m, sm.Hash()
	}
	return nil
}

func verifySignature(sm SignedManifest, m Manifest, keys KeySet) error {
	pub, ok := keys[m.KeyID]
	if !ok {
		return fmt.Errorf("signed by unknown key %q", m.KeyID)
	}
	if !ed25519.Verify(pub, sm.Raw, sm.Signature) {
		return fmt.Errorf("signature does not verify against key %q", m.KeyID)
	}
	return nil
}

func verifyLink(m Manifest, prev *Manifest, prevHash string) error {
	if prev == nil {
		if m.PreviousManifestSHA256 != "" {
			return fmt.Errorf("first manifest links to %s, an unseen predecessor", m.PreviousManifestSHA256)
		}
		return nil
	}
	if m.ProjectID != prev.ProjectID {
		return fmt.Errorf("project %q differs from the chain's %q", m.ProjectID, prev.ProjectID)
	}
	if m.PreviousManifestSHA256 != prevHash {
		return fmt.Errorf("previous manifest hash %q does not match the preceding manifest %q", m.PreviousManifestSHA256, prevHash)
	}
	if !m.After.Equal(prev.Watermark) {
		return fmt.Errorf("starts after %v but the previous manifest ended at %v", m.After, prev.Watermark)
	}
	if !m.Watermark.After(prev.Watermark) {
		return fmt.Errorf("watermark %v does not advance past %v", m.Watermark, prev.Watermark)
	}
	return nil
}

func verifyObjects(m Manifest, hasher ObjectHasher) error {
	total := 0
	for _, o := range m.Objects {
		got, err := hasher(o.Key)
		if err != nil {
			return fmt.Errorf("object %s: %w", o.Key, err)
		}
		if got != o.SHA256 {
			return fmt.Errorf("object %s has SHA-256 %s, manifest lists %s", o.Key, got, o.SHA256)
		}
		total += o.Events
	}
	if total != m.Events {
		return fmt.Errorf("manifest totals %d events but its objects hold %d", m.Events, total)
	}
	return nil
}
