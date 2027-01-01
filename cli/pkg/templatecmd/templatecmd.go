// Package templatecmd is `minerva templates`: manifest templates kept by the
// manifest service (ADR-0179).
package templatecmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

// maxFileBytes stops reading a file the service would refuse anyway.
const maxFileBytes = 1 << 20

type connectFunc func(ctx context.Context) (manifestv1.ManifestServiceClient, func(), error)

// NewCommand returns `minerva templates`.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	return newCommand(f, func(ctx context.Context) (manifestv1.ManifestServiceClient, func(), error) {
		c, err := f.Client(ctx)
		if err != nil {
			return nil, nil, err
		}
		return manifestv1.NewManifestServiceClient(c.Conn()), func() { _ = c.Close() }, nil
	})
}

var parameterTypes = map[string]manifestv1.ParameterType{
	"string":  manifestv1.ParameterType_PARAMETER_TYPE_STRING,
	"integer": manifestv1.ParameterType_PARAMETER_TYPE_INTEGER,
	"boolean": manifestv1.ParameterType_PARAMETER_TYPE_BOOLEAN,
}

var columns = []cmdutil.Column[*manifestv1.Template]{
	{Header: "ID", Value: func(t *manifestv1.Template) string { return t.GetTemplateId() }},
	{Header: "NAME", Value: func(t *manifestv1.Template) string { return t.GetName() }},
	{Header: "VERSION", Value: func(t *manifestv1.Template) string { return fmt.Sprint(t.GetLatestVersion()) }},
	{Header: "SCOPE", Value: func(t *manifestv1.Template) string {
		return strings.ToLower(strings.TrimPrefix(t.GetScope().String(), "TEMPLATE_SCOPE_"))
	}},
	{Header: "PUBLISHED", Value: func(t *manifestv1.Template) string {
		if t.GetPublishedVersion() == 0 {
			return "-"
		}
		return fmt.Sprint(t.GetPublishedVersion())
	}},
	{Header: "DESCRIPTION", Value: func(t *manifestv1.Template) string { return OneLine(t.GetDescription()) }},
}

// OneLine is a description for a table cell: one row per template.
func OneLine(s string) string { return strings.Join(strings.Fields(Printable(s)), " ") }

// Printable drops control characters other than newline and tab: whoever
// publishes a template writes its description, and it goes to a terminal.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// ParseParameter reads name[:type][=default].
func ParseParameter(s string) (*manifestv1.TemplateParameter, error) {
	decl, def, hasDefault := strings.Cut(s, "=")
	name, kind, typed := strings.Cut(decl, ":")
	if !typed {
		kind = "string"
	}
	t, ok := parameterTypes[kind]
	if !ok {
		return nil, fmt.Errorf("--param %q: the type %q is not string, integer or boolean", s, kind)
	}
	p := &manifestv1.TemplateParameter{Name: name, Type: t}
	if hasDefault {
		p.DefaultValue = &def
	}
	return p, nil
}

// ReadManifest reads the file, or stdin for "-", and removes metadata.project:
// an export names its Project, and a template cannot.
func ReadManifest(cmd *cobra.Command, file string) (string, error) {
	in := cmd.InOrStdin()
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read the manifest: %w", err)
	}
	if len(raw) > maxFileBytes {
		return "", fmt.Errorf("the manifest is larger than %d bytes", maxFileBytes)
	}
	out, removed, err := withoutProject(raw)
	if err != nil {
		return "", err
	}
	if removed {
		fmt.Fprintln(cmd.ErrOrStderr(), "note: removed metadata.project; a template applies to the Project it is used in")
	}
	return out, nil
}

// withoutProject returns raw unchanged when no document names a Project.
func withoutProject(raw []byte) (string, bool, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var (
		docs    []*yaml.Node
		removed bool
	)
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false, fmt.Errorf("invalid yaml: %w", err)
		}
		if len(doc.Content) > 0 {
			removed = dropProject(doc.Content[0]) || removed
		}
		docs = append(docs, &doc)
	}
	if !removed {
		return string(raw), false, nil
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return "", false, fmt.Errorf("write yaml: %w", err)
		}
	}
	if err := enc.Close(); err != nil {
		return "", false, fmt.Errorf("write yaml: %w", err)
	}
	return out.String(), true, nil
}

func dropProject(root *yaml.Node) bool {
	for i := 0; root.Kind == yaml.MappingNode && i+1 < len(root.Content); i += 2 {
		meta := root.Content[i+1]
		if root.Content[i].Value != "metadata" || meta.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(meta.Content); j += 2 {
			if meta.Content[j].Value == "project" {
				meta.Content = append(meta.Content[:j:j], meta.Content[j+2:]...)
				return true
			}
		}
	}
	return false
}

func newCommand(f *cmdutil.Factory, connect connectFunc) *cobra.Command {
	root := &cobra.Command{
		Use:   "templates",
		Short: "Register and manage manifest templates",
		Long: "A template is a manifest with parameters, registered in a Project and applied from the Web Console\n" +
			"or an MCP client. In a string value, ${name} stands for a parameter and $${ for a literal ${.",
	}
	var project string
	// call runs fn with a client and a friendly error.
	call := func(cmd *cobra.Command, fn func(ctx context.Context, c manifestv1.ManifestServiceClient) error) error {
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		c, done, err := connect(ctx)
		if err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		defer done()
		if err := fn(ctx, c); err != nil {
			return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
		}
		return nil
	}
	add := func(cmd *cobra.Command) {
		cmdutil.AddProjectFlag(cmd, f, &project)
		root.AddCommand(cmd)
	}

	var name, description, file string
	var params []string
	parameters := func() ([]*manifestv1.TemplateParameter, error) {
		out := make([]*manifestv1.TemplateParameter, 0, len(params))
		for _, s := range params {
			p, err := ParseParameter(s)
			if err != nil {
				return nil, err
			}
			out = append(out, p)
		}
		return out, nil
	}
	fileFlags := func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "manifest file, or - for stdin, such as the output of `minerva export` (required)")
		cmd.Flags().StringArrayVar(&params, "param", nil, "parameter as name[:string|integer|boolean][=default]; repeat for each")
		_ = cmd.MarkFlagRequired("file")
	}

	create := &cobra.Command{
		Use: "create", Short: "Register a manifest as a new template", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ps, err := parameters()
			if err != nil {
				return err
			}
			manifestYAML, err := ReadManifest(cmd, file)
			if err != nil {
				return err
			}
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				t, err := c.CreateTemplate(ctx, &manifestv1.CreateTemplateRequest{
					ProjectId: project, Name: name, Description: description, Parameters: ps, Manifest: manifestYAML,
				})
				if err != nil {
					return err
				}
				return cmdutil.PrintOutputOne(cmd, t, columns)
			})
		},
	}
	create.Flags().StringVar(&name, "name", "", "template name (required)")
	create.Flags().StringVar(&description, "description", "", "what it creates and what has to be prepared first")
	_ = create.MarkFlagRequired("name")
	fileFlags(create)
	add(create)

	addVersion := &cobra.Command{
		Use: "add-version <template-id>", Short: "Add a new version to a template", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ps, err := parameters()
			if err != nil {
				return err
			}
			manifestYAML, err := ReadManifest(cmd, file)
			if err != nil {
				return err
			}
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				v, err := c.AddTemplateVersion(ctx, &manifestv1.AddTemplateVersionRequest{
					ProjectId: project, TemplateId: args[0], Parameters: ps, Manifest: manifestYAML,
				})
				if err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, v, "added version %d\n", v.GetVersion())
			})
		},
	}
	fileFlags(addVersion)
	add(addVersion)

	add(&cobra.Command{
		Use: "list", Short: "List the templates of a Project", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				var all []*manifestv1.Template
				for token := ""; ; {
					page, err := c.ListTemplates(ctx, &manifestv1.ListTemplatesRequest{ProjectId: project, PageToken: token})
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
	})

	var version int32
	get := &cobra.Command{
		Use: "get <template-id>", Short: "Print the manifest of a template version", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				got, err := c.GetTemplate(ctx, &manifestv1.GetTemplateRequest{ProjectId: project, TemplateId: args[0], Version: version})
				if err != nil {
					return err
				}
				if d := Printable(got.GetTemplate().GetDescription()); d != "" {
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
	get.Flags().Int32Var(&version, "version", 0, "version number (default: the latest)")
	add(get)

	var yes bool
	remove := &cobra.Command{
		Use: "delete <template-id>", Short: "Delete a template; what it created stays", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ok, err := cmdutil.Confirm(cmd.InOrStdin(), cmdutil.Notes(cmd), f.IsInteractive(), yes,
				fmt.Sprintf("Delete template %s and all its versions?", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("aborted")
			}
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				if _, err := c.DeleteTemplate(ctx, &manifestv1.DeleteTemplateRequest{ProjectId: project, TemplateId: args[0]}); err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, &manifestv1.DeleteTemplateResponse{}, "deleted template %s\n", args[0])
			})
		},
	}
	remove.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	add(remove)

	confirm := func(cmd *cobra.Command, skip bool, question string) error {
		ok, err := cmdutil.Confirm(cmd.InOrStdin(), cmdutil.Notes(cmd), f.IsInteractive(), skip, question)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("aborted")
		}
		return nil
	}

	var publishVersion int32
	var publishYes bool
	publish := &cobra.Command{
		Use: "publish <template-id>", Short: "Publish a version to the Project's Organization", Args: cobra.ExactArgs(1),
		Long: "Everyone who lists templates in a Project of the Organization then reads the whole manifest of that\n" +
			"version, parameter defaults included. Only an owner of the Organization can publish. Adding a version\n" +
			"later does not change what is published.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm(cmd, publishYes, fmt.Sprintf("Publish version %d of template %s to the whole Organization?", publishVersion, args[0])); err != nil {
				return err
			}
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				t, err := c.PublishTemplate(ctx, &manifestv1.PublishTemplateRequest{ProjectId: project, TemplateId: args[0], Version: publishVersion})
				if err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, t, "published version %d of template %s\n", t.GetPublishedVersion(), args[0])
			})
		},
	}
	publish.Flags().Int32Var(&publishVersion, "version", 0, "version to publish (required)")
	publish.Flags().BoolVarP(&publishYes, "yes", "y", false, "skip the confirmation prompt")
	_ = publish.MarkFlagRequired("version")
	add(publish)

	var unpublishYes bool
	unpublish := &cobra.Command{
		Use: "unpublish <template-id>", Short: "Withdraw a published template from the Organization", Args: cobra.ExactArgs(1),
		Long: "An owner of the Organization, or who may delete templates in the owning Project, can withdraw it.\n" +
			"--project is the owning Project.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm(cmd, unpublishYes, fmt.Sprintf("Withdraw template %s from the Organization?", args[0])); err != nil {
				return err
			}
			return call(cmd, func(ctx context.Context, c manifestv1.ManifestServiceClient) error {
				res, err := c.UnpublishTemplate(ctx, &manifestv1.UnpublishTemplateRequest{ProjectId: project, TemplateId: args[0]})
				if err != nil {
					return err
				}
				return cmdutil.PrintResult(cmd, res, "withdrew template %s\n", args[0])
			})
		},
	}
	unpublish.Flags().BoolVarP(&unpublishYes, "yes", "y", false, "skip the confirmation prompt")
	add(unpublish)
	return root
}
