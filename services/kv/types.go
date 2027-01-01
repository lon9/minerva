package kv

import (
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// CreateInput is a validated-on-use CreateKVStore request.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	// Name is unique in the Environment and cannot change later.
	Name string
	// DisplayName defaults to Name when empty.
	DisplayName string
	Plan        paasv1beta1.KVPlan
	// EvictionPolicy defaults to allkeys-lru when empty.
	EvictionPolicy paasv1beta1.KVEvictionPolicy
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
}

// UpdateInput changes the fields of Resource named in UpdateMask and leaves the rest alone. A
// set Resource.Etag must match the stored one (etag.ErrMismatch otherwise).
type UpdateInput struct {
	ProjectID     string
	EnvironmentID string
	KVID          string
	Resource      *kvv1.KVStore
	UpdateMask    *fieldmaskpb.FieldMask
}

// specChange is the validated form of an UpdateInput: the spec fields to change, non-nil only.
type specChange struct {
	DisplayName    *string
	Plan           *paasv1beta1.KVPlan
	EvictionPolicy *paasv1beta1.KVEvictionPolicy
	// Labels replaces the reserved label when LabelsSet.
	Labels    map[string]string
	LabelsSet bool
}

// Limits are the per-Project ceilings on KVStores: the same static numbers for every Project.
// The defaults are provisional (todo: 決定待ち, Project単位の静的上限の既定値).
type Limits struct {
	// MaxKVStores is how many KVStores a Project may have, across its Environments.
	MaxKVStores int
	// MaxTotalMaxmemoryMiB is the sum of the plans' maxmemory over those KVStores.
	MaxTotalMaxmemoryMiB int
}

// DefaultLimits is what a Service enforces unless WithLimits says otherwise.
var DefaultLimits = Limits{MaxKVStores: 10, MaxTotalMaxmemoryMiB: 2048}

// ConnectionInfo is how to reach a KVStore from inside its Environment. It holds no password.
type ConnectionInfo struct {
	Host string
	Port int32
	User string
	// CACert is the PEM CA that signs the server certificate.
	CACert string
	// URI has no password.
	URI string
}

// Credentials are the login of a KVStore. Password is plaintext.
type Credentials struct {
	User     string
	Password string
	// URI embeds Password.
	URI string
}
