package database

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

var planToProtoEnum = map[paasv1beta1.DatabasePlan]databasev1.DatabasePlan{
	paasv1beta1.DatabasePlanNano:   databasev1.DatabasePlan_DATABASE_PLAN_NANO,
	paasv1beta1.DatabasePlanSmall:  databasev1.DatabasePlan_DATABASE_PLAN_SMALL,
	paasv1beta1.DatabasePlanMedium: databasev1.DatabasePlan_DATABASE_PLAN_MEDIUM,
}

// phaseToProtoEnum maps the CRD phase to the common phase (ADR-0136); the
// finer distinction (Provisioning, Updating, Resizing, ...) stays in status.reason.
var phaseToProtoEnum = map[paasv1beta1.DatabasePhase]commonv1.ResourcePhase{
	paasv1beta1.DatabasePhaseProvisioning: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	paasv1beta1.DatabasePhaseReady:        commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	paasv1beta1.DatabasePhaseUpdating:     commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	paasv1beta1.DatabasePhaseStopped:      commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED,
	paasv1beta1.DatabasePhaseFailed:       commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
	paasv1beta1.DatabasePhaseDeleting:     commonv1.ResourcePhase_RESOURCE_PHASE_DELETING,
}

// planFromProto maps the wire enum to the CRD plan. UNSPECIFIED maps to the empty plan, which
// the service then rejects as a missing field; a value this build does not know is refused here.
func planFromProto(plan databasev1.DatabasePlan) (paasv1beta1.DatabasePlan, error) {
	if plan == databasev1.DatabasePlan_DATABASE_PLAN_UNSPECIFIED {
		return "", nil
	}
	for crd, wire := range planToProtoEnum {
		if wire == plan {
			return crd, nil
		}
	}
	return "", invalidArgument("plan %d is not a known plan", plan)
}

func phaseToProto(db *paasv1beta1.Database) commonv1.ResourcePhase {
	if db.DeletionTimestamp != nil {
		return commonv1.ResourcePhase_RESOURCE_PHASE_DELETING
	}
	if db.Status.Phase == "" {
		// Just created: the operator has not written a status yet.
		return commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	}
	return phaseToProtoEnum[db.Status.Phase]
}

func databaseToProto(db *paasv1beta1.Database) *databasev1.Database {
	out := &databasev1.Database{
		DatabaseId:         db.Name,
		Name:               db.Spec.Name,
		Etag:               etag.FromResourceVersion(db.ResourceVersion),
		ProjectId:          db.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:      db.Labels[paasv1beta1.LabelEnvironmentID],
		DisplayName:        db.Spec.DisplayName,
		Engine:             databasev1.DatabaseEngine_DATABASE_ENGINE_POSTGRES,
		Version:            db.Spec.Version,
		Plan:               planToProtoEnum[db.Spec.Plan],
		StorageGb:          db.Spec.StorageGB,
		HighAvailability:   db.Spec.HighAvailability,
		Suspended:          db.Spec.Suspended,
		DeletionProtection: db.Spec.DeletionProtection,
		Labels:             managedlabel.Extract(db.Labels),
		Extensions:         extensionNames(db.Spec.Extensions),
		Status:             statusToProto(db),
	}
	if !db.CreationTimestamp.IsZero() {
		out.CreateTime = timestamppb.New(db.CreationTimestamp.Time)
	}
	return out
}

func extensionNames(extensions []paasv1beta1.DatabaseExtension) []string {
	var out []string
	for _, e := range extensions {
		out = append(out, string(e))
	}
	return out
}

func statusToProto(db *paasv1beta1.Database) *databasev1.DatabaseStatus {
	st := &databasev1.DatabaseStatus{
		Phase:                    phaseToProto(db),
		ReadyInstances:           db.Status.ReadyInstances,
		LastSuccessfulBackupTime: timeToProto(db.Status.LastSuccessfulBackup),
		EarliestRecoveryTime:     timeToProto(db.Status.EarliestRecoveryPoint),
	}
	if ready := apimeta.FindStatusCondition(db.Status.Conditions, paasv1beta1.ConditionDatabaseReady); ready != nil {
		st.Reason, st.Message = ready.Reason, ready.Message
	}
	if ep := db.Status.Endpoint; ep != nil {
		st.Endpoint = &databasev1.DatabaseEndpoint{Host: ep.Host, Port: ep.Port}
	}
	return st
}

func timeToProto(t *metav1.Time) *timestamppb.Timestamp {
	if t == nil || t.IsZero() {
		return nil
	}
	return timestamppb.New(t.Time)
}

func summaryToProto(s Summary) *databasev1.DatabaseSummary {
	db := &s.Database
	out := &databasev1.DatabaseSummary{
		DatabaseId:       db.Name,
		ProjectId:        db.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:    db.Labels[paasv1beta1.LabelEnvironmentID],
		ClusterId:        s.ClusterID,
		DisplayName:      db.Spec.DisplayName,
		Version:          db.Spec.Version,
		Plan:             planToProtoEnum[db.Spec.Plan],
		StorageGb:        db.Spec.StorageGB,
		HighAvailability: db.Spec.HighAvailability,
		Suspended:        db.Spec.Suspended,
		Phase:            phaseToProto(db),
	}
	if !db.CreationTimestamp.IsZero() {
		out.CreateTime = timestamppb.New(db.CreationTimestamp.Time)
	}
	return out
}

// planName is the plan as the audit log and error messages spell it.
func planName(plan paasv1beta1.DatabasePlan) string { return string(plan) }

var backupPhaseToProtoEnum = map[BackupPhase]commonv1.ResourcePhase{
	BackupPending:   commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	BackupRunning:   commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	BackupCompleted: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	BackupFailed:    commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
}

var backupReasons = map[BackupPhase]string{
	BackupPending: "Pending", BackupRunning: "Running", BackupCompleted: "Completed", BackupFailed: "Failed",
}

func backupToProto(b Backup) *databasev1.Backup {
	return &databasev1.Backup{
		BackupId:  b.Name,
		Status:    resourcestatus.New(backupPhaseToProtoEnum[b.Phase], backupReasons[b.Phase], b.Error),
		Manual:    b.Manual,
		StartTime: instantToProto(b.StartTime),
		StopTime:  instantToProto(b.StopTime),
	}
}

func instantToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
