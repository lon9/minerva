// Package optest holds the test harness shared by the cli-operator/internal/*
// command packages: an *opfactory.Factory wired to a real loopback gRPC
// server, and a root command named like the minerva-operator binary.
package optest

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// NewFactory is clitest.NewFactory for an *opfactory.Factory.
func NewFactory(t *testing.T, register func(*grpc.Server)) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	configPath, credsPath, stdout := clitest.Setup(t, register)
	return &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
		IOStreams:       cmdutil.IOStreams{In: bytes.NewReader(nil), Out: stdout, ErrOut: stdout},
	}, stdout
}

// NewRootCmd is clitest.NewRootCmd named minerva-operator.
func NewRootCmd(cmds ...*cobra.Command) *cobra.Command {
	return clitest.NewNamedRootCmd("minerva-operator", cmds...)
}
