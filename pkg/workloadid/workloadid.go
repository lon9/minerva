// Package workloadid generates and validates the identifiers of the
// application-execution resources (Application, Release, Build, Job, Function, FunctionVersion).
//
// They are used verbatim as K8s object names (Service names must be
// DNS-1035 labels, i.e. start with a lowercase letter, so a bare UUID that may
// start with a digit is unusable), as label values (<= 63 chars) and joined as
// the Deployment name <application-id>-<release-id>
// (docs/design/application-execution-design.md 3.0).
//
// Format: "<prefix>-<10 chars of [a-z0-9]>", 14 chars in total. 36^10 is about
// 3.6e15, ample for identifiers that are additionally scoped to a Namespace.
package workloadid

import (
	"crypto/rand"
	"fmt"
	"strings"
)

// Kind selects the identifier prefix.
type Kind string

const (
	Application Kind = "app"
	Release     Kind = "rel"
	Build       Kind = "bld"
	Job         Kind = "job"
	// Function and FunctionVersion identify a FaaS Function and its immutable
	// versions; the Knative Revision is named <function-id>-<version-id>
	// (docs/design/function-design.md 3, 4).
	Function        Kind = "fn"
	FunctionVersion Kind = "fnv"
	// Database identifies a managed Database; it is the name of the Database
	// CRD and of the CloudNativePG Cluster and Services derived from it
	// (docs/design/database-service-design.md 3, 4).
	Database Kind = "db"
	// KV identifies a managed KVStore; it is the name of the KVStore CRD and of the Deployment
	// and Secrets derived from it (docs/design/kv-service-design.md).
	KV Kind = "kv"
	// GitCredential identifies a Git credential; it names the GitCredential
	// CRD and the Secret holding its values (ADR-0121).
	GitCredential Kind = "gcr"
	// Secret identifies a tenant Secret of Secret Service. It is part of the AAD
	// of every version's ciphertext, so it never changes (ADR-0153).
	Secret Kind = "sec"
	// Workspace names a Workspace CRD and its Pod. Admission confines exec and Pod creation
	// to names with this prefix (ADR-0161), so no other resource may use it.
	Workspace Kind = "ws"
	// Volume names a Volume CRD and the PVC derived from it (ADR-0176).
	Volume Kind = "vol"
)

const (
	alphabet     = "abcdefghijklmnopqrstuvwxyz0123456789"
	suffixLength = 10
	// maxUnbiasedByte is the largest multiple of len(alphabet) that fits in a
	// byte; bytes at or above it are redrawn so every character is equally likely.
	maxUnbiasedByte = 256 - 256%len(alphabet)
)

// New returns a fresh identifier of the given kind.
func New(kind Kind) string {
	return string(kind) + "-" + NewSuffix()
}

// NewSuffix returns the random part of an identifier on its own, for ids that
// are only ever used joined to another name (a Job's run id).
func NewSuffix() string {
	suffix := make([]byte, 0, suffixLength)
	buf := make([]byte, suffixLength*2)
	for len(suffix) < suffixLength {
		if _, err := rand.Read(buf); err != nil {
			// crypto/rand failing means the OS entropy source is broken; no caller can recover.
			panic(fmt.Sprintf("workloadid: reading random bytes: %v", err))
		}
		for _, b := range buf {
			if int(b) >= maxUnbiasedByte {
				continue
			}
			suffix = append(suffix, alphabet[int(b)%len(alphabet)])
			if len(suffix) == suffixLength {
				break
			}
		}
	}
	return string(suffix)
}

// Valid reports whether id is a well-formed identifier of the given kind.
func Valid(kind Kind, id string) bool {
	suffix, ok := strings.CutPrefix(id, string(kind)+"-")
	if !ok || len(suffix) != suffixLength {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		if !strings.ContainsRune(alphabet, rune(suffix[i])) {
			return false
		}
	}
	return true
}
