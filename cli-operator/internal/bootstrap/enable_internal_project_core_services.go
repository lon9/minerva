package bootstrap

import (
	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

// newEnableInternalProjectCoreServicesCommand builds
// `minerva-operator bootstrap enable-internal-project-core-services`
// (ADR-0057): re-runs the same CoreServiceEnabler grants CreateProject
// makes for a new Project (e.g. notification-worker's
// "iam.security.reviewer" self-grant) against the fixed-ID internal Project
// (ADR-0025 Decision 1), which never goes through CreateProject itself.
// Idempotent - safe to run again, e.g. after a new CoreServiceEnabler is
// wired up.
func newEnableInternalProjectCoreServicesCommand(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "enable-internal-project-core-services",
		Short: "Re-run CoreServiceEnabler grants against the internal Project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.ProjectPlatform.EnableCoreServicesForInternalProject(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}

			return cmdutil.PrintResult(cmd, resp, "Enabled core services for the internal project.\n")
		},
	}
}
