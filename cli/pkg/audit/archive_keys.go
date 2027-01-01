package audit

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

var archiveSigningKeyColumns = []cmdutil.Column[*auditv1.ArchiveSigningKey]{
	{Header: "KEY_ID", Value: func(k *auditv1.ArchiveSigningKey) string { return k.KeyId }},
}

// newArchiveKeysCommand builds `minerva audit archive-keys`: the public keys that
// verify a Project's archive manifests. --pem prints them as one PEM bundle to
// save as the trusted keys file of an offline verification.
func newArchiveKeysCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var pem bool
	cmd := &cobra.Command{
		Use:   "archive-keys",
		Short: "Show the public keys that verify a Project's archive manifests",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			keys, err := client.Audit.GetArchiveSigningKeys(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if pem {
				var bundle strings.Builder
				for _, k := range keys {
					bundle.WriteString(k.PublicKeyPem)
				}
				_, err := cmd.OutOrStdout().Write([]byte(bundle.String()))
				return err
			}
			return cmdutil.PrintOutput(cmd, keys, archiveSigningKeyColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVar(&pem, "pem", false, "print the keys as one PEM bundle instead of a table")
	return cmd
}
