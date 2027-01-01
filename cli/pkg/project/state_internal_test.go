package project

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestProjectColumns_ShowStateAndRestorableUntil(t *testing.T) {
	// Arrange
	expiry := timestamppb.New(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	items := []*projectv1.Project{
		{ProjectId: "a", Name: "live", State: projectv1.ProjectState_PROJECT_STATE_ACTIVE},
		{ProjectId: "b", Name: "going", State: projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED, GracePeriodExpireTime: expiry},
	}
	var buf bytes.Buffer

	// Act
	err := cmdutil.Print(&buf, cmdutil.FormatTable, items, projectColumns)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"STATE", "active", "delete-requested", "2026-12-17"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestVisibleProjects_HidesDeletedUnlessAll(t *testing.T) {
	items := []*projectv1.Project{
		{Name: "live", State: projectv1.ProjectState_PROJECT_STATE_ACTIVE},
		{Name: "gone", State: projectv1.ProjectState_PROJECT_STATE_DELETED},
	}
	if got := visibleProjects(items, false); len(got) != 1 || got[0].Name != "live" {
		t.Errorf("default = %v, want only live", got)
	}
	if got := visibleProjects(items, true); len(got) != 2 {
		t.Errorf("--all = %d items, want 2", len(got))
	}
}
