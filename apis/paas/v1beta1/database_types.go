package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelDatabaseID labels a Database with its own id (and the objects the
	// DatabaseReconciler derives from it) so they can be listed cheaply.
	LabelDatabaseID = "paas.dev/database-id"

	// AnnotationSkipTombstone on a Database tells the DatabaseReconciler not to leave a
	// restore tombstone when it goes (ADR-0118): a Project being deleted gets no grace period.
	AnnotationSkipTombstone = "paas.dev/skip-tombstone"

	// AnnotationForceStopReason on a Database carries the Operator's reason for stopping it.
	// The DatabaseReconciler puts it in the notification it raises when the Database reaches
	// Stopped; starting the Database clears it.
	AnnotationForceStopReason = "paas.dev/force-stop-reason"

	// DatabaseOwnerName is both the database bootstrapped in every Database and the
	// non-superuser role that owns it: the one identity tenants connect as (spike D6).
	DatabaseOwnerName = "app"

	// WorkloadKindDatabase is the LabelWorkloadKind value of a Database's Pods.
	WorkloadKindDatabase = "database"

	// DatabaseFinalizer holds a Database until the DatabaseReconciler has seen
	// its CNPG Cluster (and so its Pods and PVCs) go away, so recreating a
	// Database under the same name never meets the old volumes.
	DatabaseFinalizer = "paas.dev/database"

	// ConditionDatabaseReady is the only Database condition type; the reason of
	// a False Ready says why (Provisioning, Updating, Resizing, Stopping,
	// Stopped, ClusterUnrecoverable, BackupNotConfigured, Deleting).
	ConditionDatabaseReady = "Ready"

	// ConditionDatabaseBackupHealthy is present only while backups are configured and the
	// Database is not stopped. It is False with reason BackupStale once the last successful
	// backup is older than 26 hours (ADR-0118 Decision 6).
	ConditionDatabaseBackupHealthy = "BackupHealthy"
)

// DatabaseEngine is the database engine; v1 is PostgreSQL only (ADR-0116).
// +kubebuilder:validation:Enum=Postgres
type DatabaseEngine string

const DatabaseEnginePostgres DatabaseEngine = "Postgres"

// DatabasePlan is a fixed CPU/memory/storage-cap/max_connections tuple
// (database-service-design.md ch.4).
// +kubebuilder:validation:Enum=db.nano;db.small;db.medium
type DatabasePlan string

const (
	DatabasePlanNano   DatabasePlan = "db.nano"
	DatabasePlanSmall  DatabasePlan = "db.small"
	DatabasePlanMedium DatabasePlan = "db.medium"
)

// DatabaseExtension is a PostgreSQL extension by its own name (ADR-0184 rule 7).
// +kubebuilder:validation:Enum=vector
type DatabaseExtension string

// DatabaseExtensionVector is pgvector.
const DatabaseExtensionVector DatabaseExtension = "vector"

// DatabasePhase is the coarse lifecycle state of a Database.
// +kubebuilder:validation:Enum=Provisioning;Ready;Updating;Stopped;Failed;Deleting
type DatabasePhase string

const (
	DatabasePhaseProvisioning DatabasePhase = "Provisioning"
	DatabasePhaseReady        DatabasePhase = "Ready"
	// DatabasePhaseUpdating covers a rolling update, a plan or HA change, a
	// major upgrade, a stop or start in flight, and a volume resize.
	DatabasePhaseUpdating DatabasePhase = "Updating"
	DatabasePhaseStopped  DatabasePhase = "Stopped"
	DatabasePhaseFailed   DatabasePhase = "Failed"
	DatabasePhaseDeleting DatabasePhase = "Deleting"
)

// DatabaseRestoreSource names the Database whose backups seed a new one. It is
// only meaningful at creation: a restore is always a new Database (ADR-0118).
type DatabaseRestoreSource struct {
	// DatabaseID is the source Database's id, which may already be deleted
	// while its backups are within the retention grace.
	// +kubebuilder:validation:MinLength=1
	DatabaseID string `json:"databaseID"`
	// TargetTime is the point in time to recover to; nil means the latest.
	TargetTime *metav1.Time `json:"targetTime,omitempty"`
}

// DatabaseSpec defines a managed PostgreSQL instance. Project and Environment
// come from the labels (LabelProjectID, LabelEnvironmentID), as for Application.
//
// +kubebuilder:validation:XValidation:rule="self.plan == 'db.nano' ? self.storageGB <= 10 : (self.plan == 'db.small' ? self.storageGB <= 100 : self.storageGB <= 500)",message="storageGB exceeds the cap of the plan"
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.restoreFrom) == has(oldSelf.restoreFrom) && (!has(self.restoreFrom) || self.restoreFrom == oldSelf.restoreFrom)",message="restoreFrom is immutable"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.extensions) || (has(self.extensions) && oldSelf.extensions.all(e, e in self.extensions))",message="extensions can only be added"
type DatabaseSpec struct {
	// Name identifies the Database within its Environment (ADR-0130): a DNS-1035 label of at
	// most 40 characters. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	// +kubebuilder:default=Postgres
	Engine DatabaseEngine `json:"engine,omitempty"`
	// Version is the PostgreSQL major version. It can only move forward: CNPG
	// refuses a downgrade, so going back is a restore (spike D8).
	// +kubebuilder:validation:Enum="16";"17";"18";"19"
	// +kubebuilder:validation:XValidation:rule="int(self) >= int(oldSelf)",message="version can only move forward"
	Version string       `json:"version"`
	Plan    DatabasePlan `json:"plan"`
	// StorageGB can only grow.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=500
	// +kubebuilder:validation:XValidation:rule="self >= oldSelf",message="storageGB can only grow"
	StorageGB int32 `json:"storageGB"`
	// HighAvailability runs three instances with one synchronous replica.
	HighAvailability bool `json:"highAvailability,omitempty"`
	// Suspended hibernates the cluster: Pods are removed, PVCs stay.
	Suspended bool `json:"suspended,omitempty"`
	// DeletionProtection is enforced by database-admin, which refuses
	// DeleteDatabase while it is true. It is not omitempty: a false must reach
	// the API server instead of being replaced by the default.
	// +kubebuilder:default=true
	// +optional
	DeletionProtection bool                   `json:"deletionProtection"`
	RestoreFrom        *DatabaseRestoreSource `json:"restoreFrom,omitempty"`
	// Extensions are the PostgreSQL extensions the platform creates, because the owner is not
	// allowed to: only a trusted extension can be created without superuser. They can only be
	// added: dropping one would drop the columns that use it.
	// +listType=set
	// +kubebuilder:validation:MaxItems=8
	Extensions []DatabaseExtension `json:"extensions,omitempty"`
}

// DatabaseEndpoint is the in-cluster read-write Service of a Database.
type DatabaseEndpoint struct {
	Host string `json:"host"`
	Port int32  `json:"port"`
}

// DatabaseStatus is the observed state of a Database, written by the Orchestrator.
type DatabaseStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              DatabasePhase      `json:"phase,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	Endpoint           *DatabaseEndpoint  `json:"endpoint,omitempty"`
	// ReadyInstances is the number of Postgres Pods that are ready.
	ReadyInstances int32 `json:"readyInstances,omitempty"`
	// LastSuccessfulBackup and EarliestRecoveryPoint come from the CNPG Cluster
	// status once backups are enabled.
	LastSuccessfulBackup  *metav1.Time `json:"lastSuccessfulBackup,omitempty"`
	EarliestRecoveryPoint *metav1.Time `json:"earliestRecoveryPoint,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Database is one dedicated PostgreSQL instance in an Environment Namespace,
// realised as a CloudNativePG Cluster (ADR-0116).
type Database struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   DatabaseSpec   `json:"spec,omitempty"`
	Status DatabaseStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// DatabaseList contains a list of Database.
type DatabaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Database `json:"items"`
}

func init() {
	register(&Database{}, &DatabaseList{})
}
