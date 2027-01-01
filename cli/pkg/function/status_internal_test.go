package function

import (
	"bytes"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

func TestFunctionColumns_ShowStatusAndReason(t *testing.T) {
	// Arrange
	fn := &functionv1.Function{
		FunctionId: "id-1", Name: "hello",
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, Reason: "NoActiveVersion", Message: "no FunctionVersion is active"},
	}
	var buf bytes.Buffer

	// Act
	err := cmdutil.Print(&buf, cmdutil.FormatTable, []*functionv1.Function{fn}, functionColumns)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"STATUS", "Stopped", "NoActiveVersion: no FunctionVersion is active"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
