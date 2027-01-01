package project

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
)

// AutoActivationThresholds are the room the ACTIVE clusters should keep below
// their placement lines (ComputePlaceableCapacity), in units and in Functions.
// Having less than either is a shortage; 0 never is one.
type AutoActivationThresholds struct {
	Units     int
	Functions int
}

func (t AutoActivationThresholds) short(room PlaceableCapacity) bool {
	return room.ActiveUnits < t.Units || room.ActiveFunctions < t.Functions
}

// ChooseStandby returns the cluster the automatic activation switches to, or ""
// to change nothing (ADR-0146 section 3,
// docs/design/cluster-autoscaling-design.md 5.4). During a shortage it is the
// first spare in registration order, whatever its architecture. A spare is a
// STANDBY cluster with a current acceptance check that can take a Project: one
// without room would not end the shortage.
func ChooseStandby(thresholds AutoActivationThresholds, clusters []projectrepo.Cluster, reserved map[string]projectrepo.ClusterUsage) string {
	if !thresholds.short(ComputePlaceableCapacity(clusters, reserved)) {
		return ""
	}
	for _, c := range clusters {
		alone := ComputePlaceableCapacity([]projectrepo.Cluster{c}, reserved)
		if alone.StandbyUnits > 0 {
			return c.ID
		}
	}
	return ""
}

// ConfiguredSpares leaves out the STANDBY clusters that are not in configured,
// project-admin's cluster list: such a cluster is being removed, and the
// services may have lost their connection to it already. The bundled cluster is
// never in the list and stays.
func ConfiguredSpares(configured []string, clusters []projectrepo.Cluster) []projectrepo.Cluster {
	return slices.DeleteFunc(slices.Clone(clusters), func(c projectrepo.Cluster) bool {
		return c.State == projectrepo.ClusterStandby && !isConfigured(configured, c.ID)
	})
}

func isConfigured(configured []string, id string) bool {
	return id == BundledClusterID || slices.Contains(configured, id)
}

// ClustersTooSmallForThresholds lists the ACTIVE and STANDBY clusters whose
// placement line is below a threshold. Activating such a cluster alone does not
// end a shortage, so the next judgement activates another spare; startup warns
// about it. A line of 0 is how a cluster is held back, not a small cluster.
func ClustersTooSmallForThresholds(thresholds AutoActivationThresholds, clusters []projectrepo.Cluster) []string {
	var ids []string
	for _, c := range clusters {
		if c.State == projectrepo.ClusterDraining || c.PlacementUnits == 0 || c.FunctionPlacement == 0 {
			continue
		}
		if c.PlacementUnits < thresholds.Units || c.FunctionPlacement < thresholds.Functions {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// clusterAutoActivationStore runs one judgement atomically:
// *projectrepo.ClusterRepository.
type clusterAutoActivationStore interface {
	AutoActivate(ctx context.Context, choose projectrepo.ChooseSpare) (projectrepo.Cluster, bool, error)
}

// ClusterActivator is project-admin's loop that activates a spare when room
// runs short. Every replica runs it; the store serialises their judgements. It
// sends no notice itself: the alert rules read the capacity gauges, which also
// cover a shortage it cannot end.
type ClusterActivator struct {
	Store      clusterAutoActivationStore
	Audit      auditlog.Recorder
	Thresholds AutoActivationThresholds
	// Configured reads project-admin's cluster list (ConfiguredSpares) at each
	// tick; nil leaves it unchecked.
	Configured func() []string
}

// Tick judges once and activates at most one spare.
func (a *ClusterActivator) Tick(ctx context.Context) error {
	var room PlaceableCapacity
	activated, switched, err := a.Store.AutoActivate(ctx,
		func(clusters []projectrepo.Cluster, reserved map[string]projectrepo.ClusterUsage) string {
			room = ComputePlaceableCapacity(clusters, reserved)
			if a.Configured != nil {
				clusters = ConfiguredSpares(a.Configured(), clusters)
			}
			return ChooseStandby(a.Thresholds, clusters, reserved)
		})
	if err != nil {
		return fmt.Errorf("project: activate a standby cluster: %w", err)
	}
	if !switched {
		return nil
	}
	slog.InfoContext(ctx, "project: activated a standby workload cluster",
		"cluster_id", activated.ID, "arch", activated.Arch,
		"active_units_left", room.ActiveUnits, "active_functions_left", room.ActiveFunctions)
	a.audit(ctx, activated.ID, room)
	return nil
}

// audit records the switch as SetClusterState records an operator's, with the
// room that was left when it was decided.
func (a *ClusterActivator) audit(ctx context.Context, clusterID string, room PlaceableCapacity) {
	metadata, err := json.Marshal(struct {
		From            projectrepo.ClusterState `json:"from"`
		To              projectrepo.ClusterState `json:"to"`
		Automatic       bool                     `json:"automatic"`
		ActiveUnits     int                      `json:"active_units"`
		ActiveFunctions int                      `json:"active_functions"`
	}{projectrepo.ClusterStandby, projectrepo.ClusterActive, true, room.ActiveUnits, room.ActiveFunctions})
	if err != nil {
		slog.ErrorContext(ctx, "project: encode cluster audit metadata", "cluster_id", clusterID, "error", err)
		return
	}
	a.Audit.Record(ctx, auditlog.Event{
		ProjectID:    InternalProjectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      auditSystemActorID,
		Action:       auditActionClusterStateChange,
		ResourceType: auditResourceCluster,
		ResourceID:   clusterID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     string(metadata),
	})
}

// Run judges every interval until ctx ends.
func (a *ClusterActivator) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := a.Tick(ctx); err != nil && ctx.Err() == nil {
			logger.Error("project: automatic cluster activation failed", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
