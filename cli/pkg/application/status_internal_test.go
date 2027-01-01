package application

import (
	"bytes"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestApplicationColumns_ShowFailureReasonNotJustReplicas(t *testing.T) {
	// Arrange
	app := &applicationv1.Application{
		ApplicationId: "id-1", Name: "web",
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "ImagePullBackOff", Message: "pull denied"},
	}
	var buf bytes.Buffer

	// Act
	err := cmdutil.Print(&buf, cmdutil.FormatTable, []*applicationv1.Application{app}, applicationColumns)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"STATUS", "REASON", "Failed", "ImagePullBackOff: pull denied"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
