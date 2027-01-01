// Package templates is `minerva-operator templates`: the common manifest
// templates every Project can apply (ADR-0179 decision 5).
package templates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/templatecmd"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

var columns = []cmdutil.Column[*manifestv1.Template]{
	{Header: "ID", Value: func(t *manifestv1.Template) string { return t.GetTemplateId() }},
	{Header: "NAME", Value: func(t *manifestv1.Template) string { return t.GetName() }},
	{Header: "VERSION", Value: func(t *manifestv1.Template) string { return fmt.Sprint(t.GetLatestVersion()) }},
	{Header: "DESCRIPTION", Value: func(t *manifestv1.Template) string { return templatecmd.OneLine(t.GetDescription()) }},
	{Header: "UPDATED_AT", Value: func(t *manifestv1.Template) string { return cmdutil.FormatTime(t.GetUpdateTime()) }},
}

// NewCommand builds `minerva-operator templates ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:   "templates",
		Short: "Manage the common manifest templates of every Project",
		Long: "A common template is readable, and applicable with their own permissions, by every Project that uses\n" +
			"the manifest service. It must not hold secret values.",
	}
	root.AddCommand(newList(f), newGet(f), newCreate(f), newAddVersion(f), newDelete(f))
	return root
}

// call runs fn against ManifestPlatformAdminService.
func call(cmd *cobra.Command, f *opfactory.Factory, fn func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error) error {
	ctx := cmd.Context()
	client, err := f.Client(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := fn(ctx, manifestv1.NewManifestPlatformAdminServiceClient(client.Conn())); err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	return nil
}

func newList(f *opfactory.Factory) *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List the common templates", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return call(cmd, f, func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error {
				var all []*manifestv1.Template
				for token := ""; ; {
					page, err := c.ListCommonTemplates(ctx, &manifestv1.ListCommonTemplatesRequest{PageToken: token})
					if err != nil {
						return err
					}
					all = append(all, page.GetTemplates()...)
					if token = page.GetNextPageToken(); token == "" {
						return cmdutil.PrintOutput(cmd, all, columns)
					}
				}
			})
		},
	}
}

func newGet(f *opfactory.Factory) *cobra.Command {
	var version int32
	cmd := &cobra.Command{
		Use: "get <template-id>", Short: "Print the manifest of a common template version", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return call(cmd, f, func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error {
				got, err := c.GetCommonTemplate(ctx, &manifestv1.GetCommonTemplateRequest{TemplateId: args[0], Version: version})
				if err != nil {
					return err
				}
				if d := templatecmd.Printable(got.GetTemplate().GetDescription()); d != "" {
					fmt.Fprintln(cmd.ErrOrStderr(), d)
				}
				for _, p := range got.GetVersion().GetParameters() {
					kind := strings.ToLower(strings.TrimPrefix(p.GetType().String(), "PARAMETER_TYPE_"))
					def := ""
					if p.DefaultValue != nil {
						def = "=" + p.GetDefaultValue()
					}
					fmt.Fprintf(cmd.ErrOrStderr(), "parameter %s:%s%s\n", p.GetName(), kind, def)
				}
				_, err = io.WriteString(cmd.OutOrStdout(), got.GetVersion().GetManifest())
				return err
			})
		},
	}
	cmd.Flags().Int32Var(&version, "version", 0, "version number (default: the latest)")
	return cmd
}

// content is what create and add-version read from their flags.
type content struct {
	file   string
	params []string
}

func (c *content) flags(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&c.file, "file", "f", "", "manifest file, or - for stdin (required)")
	cmd.Flags().StringArrayVar(&c.params, "param", nil, "parameter as name[:string|integer|boolean][=default]; repeat for each")
	_ = cmd.MarkFlagRequired("file")
}

func (c *content) read(cmd *cobra.Command) (string, []*manifestv1.TemplateParameter, error) {
	params := make([]*manifestv1.TemplateParameter, 0, len(c.params))
	for _, s := range c.params {
		p, err := templatecmd.ParseParameter(s)
		if err != nil {
			return "", nil, err
		}
		params = append(params, p)
	}
	manifestYAML, err := templatecmd.ReadManifest(cmd, c.file)
	return manifestYAML, params, err
}

// confirm asks before a change every Project sees.
func confirm(cmd *cobra.Command, f *opfactory.Factory, yes bool, question string) error {
	ok, err := cmdutil.Confirm(f.IOStreams.In, cmdutil.Notes(cmd), f.IsInteractive(), yes, question)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("aborted")
	}
	return nil
}

func newCreate(f *opfactory.Factory) *cobra.Command {
	var in content
	var name, description string
	var yes bool
	cmd := &cobra.Command{
		Use: "create", Short: "Register a common template", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			manifestYAML, params, err := in.read(cmd)
			if err != nil {
				return err
			}
			// Stdin holds the manifest, so it cannot also answer the question.
			if in.file == "-" && !yes {
				return errors.New("pass --yes when the manifest is read from stdin")
			}
			if err := confirm(cmd, f, yes, fmt.Sprintf("Register common template %q for every Project?", name)); err != nil {
				return err
			}
			return call(cmd, f, func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error {
				t, err := c.CreateCommonTemplate(ctx, &manifestv1.CreateCommonTemplateRequest{
					Name: name, Description: description, Parameters: params, Manifest: manifestYAML,
				})
				if err != nil {
					return err
				}
				return cmdutil.PrintOutputOne(cmd, t, columns)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "template name (required)")
	cmd.Flags().StringVar(&description, "description", "", "what it creates and what has to be prepared first")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	_ = cmd.MarkFlagRequired("name")
	in.flags(cmd)
	return cmd
}

func newAddVersion(f *opfactory.Factory) *cobra.Command {
	var in content
	var yes bool
	cmd := &cobra.Command{
		Use: "add-version <template-id>", Short: "Add a version to a common template", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			manifestYAML, params, err := in.read(cmd)
			if err != nil {
				return err
			}
			if in.file == "-" && !yes {
				return errors.New("pass --yes when the manifest is read from stdin")
			}
			if err := confirm(cmd, f, yes, fmt.Sprintf("Make this the latest version of %s for every Project?", args[0])); err != nil {
				return err
			}
			return call(cmd, f, func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error {
				v, err := c.AddCommonTemplateVersion(ctx, &manifestv1.AddCommonTemplateVersionRequest{
					TemplateId: args[0], Parameters: params, Manifest: manifestYAML,
				})
				if err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, v, "added version %d\n", v.GetVersion())
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	in.flags(cmd)
	return cmd
}

func newDelete(f *opfactory.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "delete <template-id>", Short: "Delete a common template; what it created stays", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm(cmd, f, yes, fmt.Sprintf("Delete common template %s and all its versions?", args[0])); err != nil {
				return err
			}
			return call(cmd, f, func(ctx context.Context, c manifestv1.ManifestPlatformAdminServiceClient) error {
				if _, err := c.DeleteCommonTemplate(ctx, &manifestv1.DeleteCommonTemplateRequest{TemplateId: args[0]}); err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, &manifestv1.DeleteCommonTemplateResponse{}, "deleted common template %s\n", args[0])
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
