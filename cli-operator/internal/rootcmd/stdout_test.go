package rootcmd

import (
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"
)

// directStdout is cli/pkg/rootcmd's list for this CLI: the uses that read the format themselves,
// write only text mode, or print content as it is. A new entry needs such a reason.
var directStdout = map[string]int{
	"clusters/cmd.go":          1,
	"clusters/create_cmd.go":   1,
	"clusters/join_cmd.go":     1,
	"clusters/preflight.go":    1,
	"clusters/remove_cmd.go":   1,
	"clusters/verify_cmd.go":   1,
	"metering/cmd.go":          2,
	"notifications/cmd.go":     1,
	"organizations/cmd.go":     2,
	"orphanedresources/cmd.go": 1,
	"projects/cmd.go":          4,
	"projects/deletions.go":    2,
	"rootcmd/rootcmd.go":       1,
	"serviceaccounts/cmd.go":   2,
	"systembuckets/cmd.go":     1,
	"templates/cmd.go":         1,
}

func TestCommands_WriteToStdoutThroughCmdutil(t *testing.T) {
	clitest.CheckDirectStdout(t, "..", directStdout)
}
