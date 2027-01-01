package project_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

// ADR-0147: taking a cluster that never took a Project out of the registry.

func removeCluster(t testing.TB, h clusterOpsHarness, id string, headers map[string]string) error {
	_, err := h.server.RemoveCluster(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RemoveClusterRequest{ClusterId: id}, headers)))
	return err
}

func TestPlatformServer_RemoveCluster_RemovesAndAudits(t *testing.T) {
	h := newClusterOpsHarness(t, &fakeClusterOperator{}, project.WithConfiguredClusters(func() []string { return []string{"w2"} }))

	if err := removeCluster(t, h, "w1", operatorHeaders()); err != nil {
		t.Fatalf("RemoveCluster: %v", err)
	}

	if len(h.ops.removed) != 1 || h.ops.removed[0] != "w1" || len(h.audit.Events) != 1 {
		t.Fatalf("removed = %v, audit events = %d, want w1 once", h.ops.removed, len(h.audit.Events))
	}
	e := h.audit.Events[0]
	if e.Action != "project.clusters.delete" || e.ResourceType != "cluster" || e.ResourceID != "w1" ||
		e.ActorType != auditlog.ActorOperator || e.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v", e)
	}
}

func TestPlatformServer_RemoveCluster_Refusals(t *testing.T) {
	for name, tt := range map[string]struct {
		id      string
		headers map[string]string
		opsErr  error
		code    connect.Code
		// reached says whether the repository was asked.
		reached bool
	}{
		// The startup sync would register it again.
		"still in project-admin's list": {id: "w2", headers: operatorHeaders(), code: connect.CodeFailedPrecondition},
		"the bundled cluster":           {id: "default", headers: operatorHeaders(), code: connect.CodeFailedPrecondition},
		"not an ID":                     {id: "W1", headers: operatorHeaders(), code: connect.CodeInvalidArgument},
		"a trusted system service": {id: "w1", headers: trustedSystemServiceHeaders,
			code: connect.CodePermissionDenied},
		"it has left STANDBY": {id: "w1", headers: operatorHeaders(), opsErr: projectrepo.ErrClusterNotRemovable,
			code: connect.CodeFailedPrecondition, reached: true},
		"it is not registered": {id: "w1", headers: operatorHeaders(), opsErr: projectrepo.ErrNotFound,
			code: connect.CodeNotFound, reached: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newClusterOpsHarness(t, &fakeClusterOperator{err: tt.opsErr}, project.WithConfiguredClusters(func() []string { return []string{"w2"} }))

			err := removeCluster(t, h, tt.id, tt.headers)

			if connect.CodeOf(err) != tt.code {
				t.Errorf("err = %v, want %v", err, tt.code)
			}
			if (len(h.ops.removed) == 1) != tt.reached {
				t.Errorf("removed = %v, want the repository reached: %v", h.ops.removed, tt.reached)
			}
		})
	}
}

// A cluster taken out of project-admin's list is being removed: the services
// may have lost it already, so it must not take Projects.
func TestPlatformServer_SetClusterState_ActivatesOnlyAConfiguredCluster(t *testing.T) {
	for name, tt := range map[string]struct {
		id, state string
		refused   bool
	}{
		"not configured":               {id: "w1", state: "ACTIVE", refused: true},
		"configured":                   {id: "w2", state: "ACTIVE"},
		"the bundled cluster":          {id: "default", state: "ACTIVE"},
		"draining an unconfigured one": {id: "w1", state: "DRAINING"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newClusterOpsHarness(t, &fakeClusterOperator{}, project.WithConfiguredClusters(func() []string { return []string{"w2"} }))

			_, err := h.server.SetClusterState(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SetClusterStateRequest{ClusterId: tt.id, State: tt.state}, operatorHeaders())))

			if tt.refused && (connect.CodeOf(err) != connect.CodeFailedPrecondition || len(h.ops.states) != 0) {
				t.Errorf("err = %v, states = %v, want it refused before the repository", err, h.ops.states)
			}
			// The harness lists w1 alone, so the answer for another ID is
			// NotFound after the change was made.
			if !tt.refused && len(h.ops.states) != 1 {
				t.Errorf("err = %v, states = %v, want the change made", err, h.ops.states)
			}
		})
	}
}
