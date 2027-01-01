package manifestcmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/sdk/go/manifest"
)

type readerFunc func(ctx context.Context) (manifest.LiveReader, func(), error)

// NewExportCommand returns `minerva export`.
func NewExportCommand(f *cmdutil.Factory) *cobra.Command {
	return newExportCommand(f, clientReader(f))
}

func clientReader(f *cmdutil.Factory) readerFunc {
	return func(ctx context.Context) (manifest.LiveReader, func(), error) {
		c, err := f.Client(ctx)
		if err != nil {
			return nil, nil, err
		}
		return manifest.ClientReader{
			Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
			PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret,
		}, func() { _ = c.Close() }, nil
	}
}

func newExportCommand(f *cmdutil.Factory, newReader readerFunc) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "export --project <project>",
		Short: "Write a Project's existing resources as a manifest",
		Long: "Read a Project's live resources and print them as a manifest that `minerva apply` accepts.\n" +
			"The manifest goes to stdout (redirect it to a file); anything that could not be exported is reported on stderr.\n" +
			"Only the latest revision of each Config is written, and secret values are never exported: a Config\n" +
			"references its secrets by name and version.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if project == "" {
				return errors.New("--project is required")
			}
			if format, err := cmdutil.OutputFormat(cmd); err != nil {
				return err
			} else if format == cmdutil.FormatJSON {
				return errors.New("--output json is not supported here: export writes a YAML manifest")
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			reader, done, err := newReader(ctx)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			defer done()
			doc, warnings, err := manifest.ExportProject(ctx, reader, project, environment)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			for _, w := range warnings {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning:", w)
			}
			_, err = cmd.OutOrStdout().Write(doc)
			return err
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Project id or name (required)")
	cmd.Flags().StringVar(&environment, "environment", "", "export only this Environment and what lives in it")
	return cmd
}
