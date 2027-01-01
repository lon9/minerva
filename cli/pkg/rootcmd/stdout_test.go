package rootcmd

import (
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"
)

// directStdout lists the uses of cmd.OutOrStdout() outside cmdutil, by file. Everything else goes
// through cmdutil's PrintOutput, PrintResult and Notes, which keep stdout to one document under
// `-o json`. A new entry needs a reason: it prints raw content, chooses the format itself, or
// writes only text mode.
var directStdout = map[string]int{
	// Content that is the output: files, logs, manifests, credentials files.
	"audit/archive_keys.go":      1,
	"build/build.go":             2,
	"function/invoke.go":         1,
	"manifestcmd/export.go":      1,
	"pubsub/credentials.go":      1,
	"rootcmd/rootcmd.go":         1,
	"secret/secret.go":           1,
	"storage/objects.go":         1,
	"templatecmd/templatecmd.go": 1,
	"workspace/cmd.go":           4, // one of them is the text form of `images`
	// The format was read before, and the rest of the text is for text mode only.
	"ai/analyze.go":                    3,
	"ai/chat.go":                       1,
	"ai/design.go":                     2,
	"ai/usage.go":                      1,
	"configrevision/configrevision.go": 2,
	"domain/domain.go":                 1,
	"function/source.go":               1,
	"iam/serviceaccounts.go":           1,
	"manifestcmd/manifestcmd.go":       3,
	"metering/usage.go":                4,
	"pubsub/messages.go":               1,
	"release/release.go":               2,
	"storage/credentials.go":           1,
	"workloadobs/workloadobs.go":       2,
}

func TestCommands_WriteToStdoutThroughCmdutil(t *testing.T) {
	clitest.CheckDirectStdout(t, "..", directStdout, "cmdutil", "clitest")
}
