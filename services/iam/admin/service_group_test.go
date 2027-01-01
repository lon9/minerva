package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeServiceGroupStore struct {
	ids        map[string]string
	gotProject string
	gotNames   []string
	err        error
}

func (f *fakeServiceGroupStore) EnsureByName(_ context.Context, projectID, name string) (string, error) {
	f.gotProject = projectID
	f.gotNames = append(f.gotNames, name)
	if f.err != nil {
		return "", f.err
	}
	if f.ids == nil {
		f.ids = map[string]string{}
	}
	if _, ok := f.ids[name]; !ok {
		f.ids[name] = "group-" + name
	}
	return f.ids[name], nil
}

type fakeServiceGroupMembers struct {
	added      []string
	removed    []string
	addErr     error
	removeErr  error
	gotMembers []rbac.Principal
}

func (f *fakeServiceGroupMembers) AddMember(_ context.Context, groupID string, member rbac.Principal) error {
	f.added = append(f.added, groupID)
	f.gotMembers = append(f.gotMembers, member)
	return f.addErr
}

func (f *fakeServiceGroupMembers) RemoveMember(_ context.Context, groupID string, member rbac.Principal) error {
	f.removed = append(f.removed, groupID)
	f.gotMembers = append(f.gotMembers, member)
	return f.removeErr
}

func TestServiceGroupService_Ensure_CreatesTheServiceGroupInTheInternalProject(t *testing.T) {
	// Arrange
	store := &fakeServiceGroupStore{}
	svc := admin.NewServiceGroupService(store, &fakeServiceGroupMembers{}, "internal-project")

	// Act
	id, err := svc.Ensure(context.Background(), "build")

	// Assert
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if id != "group-build-controllers" || store.gotProject != "internal-project" {
		t.Fatalf("Ensure = %q in %q, want group-build-controllers in internal-project", id, store.gotProject)
	}
}

func TestServiceGroupService_Ensure_RejectsAnEmptyServiceName(t *testing.T) {
	// Arrange
	store := &fakeServiceGroupStore{}
	svc := admin.NewServiceGroupService(store, &fakeServiceGroupMembers{}, "internal-project")

	// Act
	_, err := svc.Ensure(context.Background(), "")

	// Assert
	if err == nil {
		t.Fatal("Ensure(\"\") = nil, want an error")
	}
	if len(store.gotNames) != 0 {
		t.Fatalf("store was called with %v for an empty service name", store.gotNames)
	}
}

func TestServiceGroupService_Join_AddsTheServiceAccountToTheServiceGroup(t *testing.T) {
	// Arrange
	members := &fakeServiceGroupMembers{}
	svc := admin.NewServiceGroupService(&fakeServiceGroupStore{}, members, "internal-project")

	// Act
	err := svc.Join(context.Background(), "orchestrator", "sa-cluster-b")

	// Assert
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	want := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-cluster-b"}
	if len(members.added) != 1 || members.added[0] != "group-orchestrator-controllers" || members.gotMembers[0] != want {
		t.Fatalf("AddMember got groups=%v members=%v, want group-orchestrator-controllers / %+v", members.added, members.gotMembers, want)
	}
}

func TestServiceGroupService_Leave_RemovesTheServiceAccountAndToleratesNotAMember(t *testing.T) {
	// Arrange
	members := &fakeServiceGroupMembers{removeErr: repo.ErrNotFound}
	svc := admin.NewServiceGroupService(&fakeServiceGroupStore{}, members, "internal-project")

	// Act
	err := svc.Leave(context.Background(), "orchestrator", "sa-cluster-b")

	// Assert
	if err != nil {
		t.Fatalf("Leave: %v, want nil when the account was not a member", err)
	}
	if len(members.removed) != 1 || members.removed[0] != "group-orchestrator-controllers" {
		t.Fatalf("RemoveMember groups = %v, want group-orchestrator-controllers", members.removed)
	}
}

func TestServiceGroupService_Join_PropagatesAMembershipError(t *testing.T) {
	// Arrange
	boom := errors.New("db down")
	svc := admin.NewServiceGroupService(&fakeServiceGroupStore{}, &fakeServiceGroupMembers{addErr: boom}, "internal-project")

	// Act
	err := svc.Join(context.Background(), "orchestrator", "sa-1")

	// Assert
	if !errors.Is(err, boom) {
		t.Fatalf("Join err = %v, want it to wrap %v", err, boom)
	}
}
