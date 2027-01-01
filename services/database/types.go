package database

import (
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// DefaultVersion is the PostgreSQL major version a Database gets when the request names none.
const DefaultVersion = "17"

// CreateInput is a validated-on-use CreateDatabase request.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	// Name is unique in the Environment and cannot change later (ADR-0130).
	Name string
	// DisplayName defaults to Name when empty.
	DisplayName string
	// Version defaults to DefaultVersion when empty.
	Version          string
	Plan             paasv1beta1.DatabasePlan
	StorageGB        int32
	HighAvailability bool
	// DeletionProtection defaults to true when nil; false has to be asked for.
	DeletionProtection *bool
	// RestoreFrom seeds the new Database from another one's backups; nil creates it empty.
	RestoreFrom *RestoreInput
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
	// Extensions the platform enables; a restore adds the source's.
	Extensions []string
}

// UpdateInput changes the fields of Resource named in UpdateMask and leaves the rest alone.
// A set Resource.Etag must match the stored one (etag.ErrMismatch otherwise).
type UpdateInput struct {
	ProjectID     string
	EnvironmentID string
	DatabaseID    string
	Resource      *databasev1.Database
	UpdateMask    *fieldmaskpb.FieldMask
}

// specChange is the validated form of an UpdateInput: the spec fields to change, non-nil ones
// only.
type specChange struct {
	DisplayName        *string
	Version            *string
	Plan               *paasv1beta1.DatabasePlan
	StorageGB          *int32
	HighAvailability   *bool
	DeletionProtection *bool
	// Extensions is the full list, which may only grow, when ExtensionsSet.
	Extensions    []paasv1beta1.DatabaseExtension
	ExtensionsSet bool
	// Labels replaces the reserved label when LabelsSet.
	Labels    map[string]string
	LabelsSet bool
}

// Limits are the per-Project ceilings on Databases (database-service-design.md 1章): the same
// static numbers for every Project until plans or billing give a reason to vary them.
type Limits struct {
	// MaxDatabases is how many Databases a Project may have, across its Environments.
	MaxDatabases int
	// MaxTotalStorageGB is the sum of storageGB over those Databases.
	MaxTotalStorageGB int
	// MaxHighAvailability is how many of them may be highly available (three instances each).
	MaxHighAvailability int
}

// DefaultLimits is what a Service enforces unless WithLimits says otherwise. One db.small at
// its cap (100 GB) fits, with room for a few more.
var DefaultLimits = Limits{MaxDatabases: 10, MaxTotalStorageGB: 500, MaxHighAvailability: 3}

// Summary is a Database with the workload cluster that holds it, for the Operator's
// cross-project views.
type Summary struct {
	ClusterID string
	Database  paasv1beta1.Database
}
