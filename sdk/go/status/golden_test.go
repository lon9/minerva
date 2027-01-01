package status

import (
	"encoding/json"
	"os"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// Golden fixtures shared with the other SDK languages (sdk/testdata/blocked.json).
func TestBlocked_MatchesTheSharedFixtures(t *testing.T) {
	data, err := os.ReadFile("../../testdata/blocked.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	var fixtures struct {
		Cases []struct {
			Name, Phase, Reason string
			Blocked             bool
		}
	}
	if err := json.Unmarshal(data, &fixtures); err != nil || len(fixtures.Cases) == 0 {
		t.Fatalf("parse fixtures: %v (%d cases)", err, len(fixtures.Cases))
	}
	for _, c := range fixtures.Cases {
		t.Run(c.Name, func(t *testing.T) {
			s := &commonv1.ResourceStatus{
				Phase:  commonv1.ResourcePhase(commonv1.ResourcePhase_value["RESOURCE_PHASE_"+c.Phase]),
				Reason: c.Reason,
			}
			if got := Blocked(s); got != c.Blocked {
				t.Errorf("Blocked(%s/%s) = %v, want %v", c.Phase, c.Reason, got, c.Blocked)
			}
		})
	}
}
