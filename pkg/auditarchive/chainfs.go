package auditarchive

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

const (
	manifestSuffix = "-manifest.json"
	signatureExt   = ".sig"
	keysDir        = "audit/keys"
)

// Report is what VerifyFS found in a bucket that verified.
type Report struct {
	// Manifests and Events count the verified chain.
	Manifests int
	Events    int
	// Orphans are manifests in the bucket that are not part of the chain: from a
	// run that wrote its manifest and then failed before being recorded (the
	// retry links around it), or one whose signature file never arrived. They
	// vouch for nothing and are reported, not trusted.
	Orphans []string
}

type storedManifest struct {
	path string
	sm   SignedManifest
	m    Manifest
}

// VerifyFS verifies a bucket synced to a directory (fsys is rooted at the bucket
// root). It reads every <run>-manifest.json that has a .sig beside it, takes the
// newest by watermark as the head and walks back through the recorded hashes, so
// a manifest removed from the middle breaks the walk. The walked chain goes
// through VerifyChain. Manifests off that chain are Orphans.
//
// It cannot see batches that were never written, or manifests removed from the
// end: that needs a head recorded out of band.
func VerifyFS(fsys fs.FS, keys KeySet) (Report, error) {
	stored, unsigned, err := readManifests(fsys)
	if err != nil {
		return Report{}, err
	}
	if len(stored) == 0 {
		return Report{Orphans: unsigned}, ErrEmptyChain
	}
	head := stored[0]
	byHash := make(map[string]storedManifest, len(stored))
	for _, s := range stored {
		byHash[s.sm.Hash()] = s
		if s.m.Watermark.After(head.m.Watermark) {
			head = s
		}
	}

	var reversed []storedManifest
	onChain := map[string]bool{}
	for cur := head; ; {
		reversed = append(reversed, cur)
		onChain[cur.path] = true
		if cur.m.PreviousManifestSHA256 == "" {
			break
		}
		prev, ok := byHash[cur.m.PreviousManifestSHA256]
		if !ok {
			return Report{}, fmt.Errorf("manifest %s links to %s, which is not in the bucket", cur.path, cur.m.PreviousManifestSHA256)
		}
		if onChain[prev.path] {
			return Report{}, fmt.Errorf("manifest %s closes a loop in the chain", prev.path)
		}
		cur = prev
	}
	slices.Reverse(reversed)

	chain := make([]SignedManifest, len(reversed))
	events := 0
	for i, s := range reversed {
		chain[i] = s.sm
		events += s.m.Events
	}
	if err := VerifyChain(chain, keys, fsHasher(fsys)); err != nil {
		return Report{}, err
	}

	orphans := unsigned
	for _, s := range stored {
		if !onChain[s.path] {
			orphans = append(orphans, s.path)
		}
	}
	slices.Sort(orphans)
	return Report{Manifests: len(chain), Events: events, Orphans: orphans}, nil
}

// readManifests loads manifests that have a signature file; paths of those
// without one are returned separately.
func readManifests(fsys fs.FS) (signed []storedManifest, unsigned []string, err error) {
	var paths []string
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(p, manifestSuffix) {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("auditarchive: list bucket: %w", err)
	}
	for _, p := range paths {
		sig, sigErr := fs.ReadFile(fsys, p+signatureExt)
		if sigErr != nil {
			unsigned = append(unsigned, p)
			continue
		}
		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, nil, fmt.Errorf("auditarchive: read %s: %w", p, err)
		}
		sm := SignedManifest{Raw: raw, Signature: sig}
		m, err := sm.Decode()
		if err != nil {
			return nil, nil, fmt.Errorf("auditarchive: %s: %w", p, err)
		}
		signed = append(signed, storedManifest{path: p, sm: sm, m: m})
	}
	return signed, unsigned, nil
}

func fsHasher(fsys fs.FS) ObjectHasher {
	return func(key string) (string, error) {
		data, err := fs.ReadFile(fsys, key)
		if err != nil {
			return "", fmt.Errorf("%w: %s", ErrObjectMissing, key)
		}
		return HashHex(data), nil
	}
}

// BucketKeyCopies reads the public keys the archive published into the bucket
// (audit/keys/<key_id>.pem). Each file must hold one key whose derived id is the
// file's name, so a key cannot be passed off under another's id.
func BucketKeyCopies(fsys fs.FS) ([]PublicKey, error) {
	entries, err := fs.ReadDir(fsys, keysDir)
	if err != nil {
		return nil, fmt.Errorf("auditarchive: read %s: %w", keysDir, err)
	}
	var out []PublicKey
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".pem" {
			continue
		}
		data, err := fs.ReadFile(fsys, path.Join(keysDir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("auditarchive: read key %s: %w", e.Name(), err)
		}
		keys, err := ParsePublicKeysPEM(data)
		if err != nil {
			return nil, fmt.Errorf("auditarchive: key file %s: %w", e.Name(), err)
		}
		if len(keys) != 1 || keys[0].KeyID+".pem" != e.Name() {
			return nil, fmt.Errorf("auditarchive: key file %s does not hold exactly the key it is named for", e.Name())
		}
		out = append(out, keys[0])
	}
	return out, nil
}

// UntrustedKeyCopies lists key ids present in the bucket that the caller does
// not trust: keys the platform never published to the tenant.
func UntrustedKeyCopies(copies []PublicKey, trusted KeySet) []string {
	var out []string
	for _, c := range copies {
		if _, ok := trusted[c.KeyID]; !ok {
			out = append(out, c.KeyID)
		}
	}
	return out
}
