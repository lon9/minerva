package project_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/projectrepo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeRevokedAgents struct {
	revoked []project.UserClient
	err     error
	asked   []project.UserClient
}

func (f *fakeRevokedAgents) Revoked(_ context.Context, clients []project.UserClient) ([]project.UserClient, error) {
	f.asked = clients
	return f.revoked, f.err
}

func agentTask(id, userID, clientID string) projectrepo.Task {
	return projectrepo.Task{ID: id, ProjectID: "p1", CreatedBy: userID, ClientID: clientID, State: projectrepo.TaskActive}
}

func tickWithAgents(active []projectrepo.Task, agents *fakeRevokedAgents, rec *fakeAuditRecorder) (*fakeSweepStore, error) {
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), withClient: active}
	envs := &fakeOwnedEnvironments{}
	sweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: envs, Deleter: envs, Locker: fakeLocker{},
		Agents: agents, Audit: rec, Now: func() time.Time { return taskNow },
	})
	return store, sweeper.Tick(context.Background())
}

func TestTaskSweeper_ClosesTheTasksOfARemovedAgent(t *testing.T) {
	active := []projectrepo.Task{
		agentTask("t1", "u-1", "c-removed"),
		agentTask("t2", "u-1", "c-kept"),
		agentTask("t3", "u-2", "c-removed"),
		agentTask("t4", "u-1", "c-removed"),
	}
	agents := &fakeRevokedAgents{revoked: []project.UserClient{{UserID: "u-1", ClientID: "c-removed"}}}
	rec := &fakeAuditRecorder{}

	store, err := tickWithAgents(active, agents, rec)

	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if !slices.Equal(store.closed, []string{"t1", "t4"}) {
		t.Fatalf("closed = %v, want [t1 t4]", store.closed)
	}
	// Each agent is asked about once, however many Tasks it has.
	if len(agents.asked) != 3 {
		t.Errorf("asked = %v, want 3 agents", agents.asked)
	}
	if len(rec.Events) != 2 || rec.Events[0].Action != "project.tasks.agentRemoved" || rec.Events[0].ResourceID != "t1" {
		t.Errorf("audit = %+v", rec.Events)
	}
}

func TestTaskSweeper_AsksNothingWithoutAgentTasks(t *testing.T) {
	agents := &fakeRevokedAgents{err: errors.New("must not be called")}

	if _, err := tickWithAgents(nil, agents, &fakeAuditRecorder{}); err != nil || agents.asked != nil {
		t.Fatalf("Tick = %v, asked = %v", err, agents.asked)
	}
}

func TestTaskSweeper_KeepsSweepingWhenIAMCannotBeAsked(t *testing.T) {
	agents := &fakeRevokedAgents{err: errors.New("iam down")}

	store, err := tickWithAgents([]projectrepo.Task{agentTask("t1", "u-1", "c-1")}, agents, &fakeAuditRecorder{})

	if err == nil || len(store.closed) != 0 {
		t.Fatalf("err = %v, closed = %v", err, store.closed)
	}
	if store.cutoff.IsZero() {
		t.Error("the sweep stopped before purging closed tasks")
	}
}

type fakeRevokedRPC struct {
	batches []int
}

func (f *fakeRevokedRPC) CheckRevokedMcpClients(_ context.Context, req *iamv1.CheckRevokedMcpClientsRequest, _ ...grpc.CallOption) (*iamv1.CheckRevokedMcpClientsResponse, error) {
	f.batches = append(f.batches, len(req.GetClients()))
	return &iamv1.CheckRevokedMcpClientsResponse{Revoked: req.GetClients()[:1]}, nil
}

func TestIAMRevokedAgents_AsksInBatches(t *testing.T) {
	clients := make([]project.UserClient, 501)
	for i := range clients {
		clients[i] = project.UserClient{UserID: "u", ClientID: string(rune('a' + i%26))}
	}
	rpc := &fakeRevokedRPC{}

	got, err := project.NewIAMRevokedAgents(rpc).Revoked(context.Background(), clients)

	if err != nil || !slices.Equal(rpc.batches, []int{500, 1}) || len(got) != 2 {
		t.Fatalf("got %d, batches %v, err %v", len(got), rpc.batches, err)
	}
}
