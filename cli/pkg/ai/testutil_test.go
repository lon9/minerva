package ai_test

import (
	"bytes"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/ai"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// newTestFactory mirrors cli/pkg/metering/testutil_test.go. stdin feeds the
// commands that read the API key from standard input.
func newTestFactory(t *testing.T, srv aiv1.AiServiceServer, stdin string) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	f, stdout = clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		aiv1.RegisterAiServiceServer(grpcSrv, srv)
	})
	f.IOStreams.In = strings.NewReader(stdin)
	return f, stdout
}

func execAICommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	var root = clitest.NewRootCmd(ai.NewCommand(f))
	return clitest.Exec(t, root, stdout, args...)
}
