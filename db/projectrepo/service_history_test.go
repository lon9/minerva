package projectrepo_test

import (
	"context"
	"reflect"
	"testing"
)

// ADR-0076 Decision 5: cleanup goes to every service a Project ever enabled, so the record
// outlives DisableService.

func (f enablementFixture) everEnabled(t *testing.T, projectID string) []string {
	t.Helper()
	got, err := f.enablements.ListEverEnabled(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListEverEnabled: %v", err)
	}
	return got
}

func TestServiceEnablementRepository_TheHistoryOutlivesDisableAndReEnable(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	other := f.newProject(t, "other")
	f.enable(t, id, "storage", "config")
	f.enable(t, other, "kv")

	// Act
	if err := f.enablements.Delete(ctx, id, "storage"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	afterDisable := f.everEnabled(t, id)
	f.enable(t, id, "storage")
	afterReEnable := f.everEnabled(t, id)

	// Assert
	want := []string{"config", "storage"}
	if !reflect.DeepEqual(afterDisable, want) || !reflect.DeepEqual(afterReEnable, want) {
		t.Fatalf("ever enabled = %v then %v, want %v both times", afterDisable, afterReEnable, want)
	}
}

func TestServiceEnablementRepository_AFailedEnableLeavesNoHistory(t *testing.T) {
	// Arrange
	f := newEnablementFixture(t)

	// Act
	_, err := f.enablements.Create(context.Background(), "99999999-9999-9999-9999-999999999999", "storage", enabledBy)

	// Assert
	if err == nil {
		t.Fatal("Create succeeded for an unknown project")
	}
	if got := f.everEnabled(t, "99999999-9999-9999-9999-999999999999"); len(got) != 0 {
		t.Fatalf("ever enabled = %v, want nothing", got)
	}
}
