package clusters

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
)

// A dependency left out would fail only where a join first uses it, such as the
// SSH of a k3s cluster after its guards.
func TestJoinDeps_WiresEveryDependency(t *testing.T) {
	f := &opfactory.Factory{}

	deps := reflect.ValueOf(joinDeps(&cobra.Command{}, f, clusterconfig.Config{}, preflight.Options{}))

	for i := range deps.NumField() {
		name := deps.Type().Field(i).Name
		// Confirm is nil where there is nobody to ask.
		if name != "Confirm" && deps.Field(i).IsNil() {
			t.Errorf("%s is not set", name)
		}
	}
}
