package ai

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// maxRequirementsBytes mirrors the server's 16KiB cap on requirements.
const maxRequirementsBytes = 16 * 1024

type designPlanRow struct {
	Kind   string `json:"kind" yaml:"kind"`
	Name   string `json:"name" yaml:"name"`
	Action string `json:"action" yaml:"action"`
}

type designRow struct {
	Summary      string          `json:"summary" yaml:"summary"`
	DesignNotes  []string        `json:"designNotes" yaml:"designNotes"`
	ManifestYAML string          `json:"manifestYaml" yaml:"manifestYaml"`
	Plan         []designPlanRow `json:"plan" yaml:"plan"`
	Unsupported  []string        `json:"unsupported" yaml:"unsupported"`
	Assumptions  []string        `json:"assumptions" yaml:"assumptions"`
	Valid        bool            `json:"valid" yaml:"valid"`
	Errors       []string        `json:"errors" yaml:"errors"`
}

func newDesignCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, file string
	cmd := &cobra.Command{
		Use:   "design",
		Short: "Ask the AI to design a manifest from natural-language requirements",
		Long: "Read requirements (a file, or - for standard input) and have the AI design the resources as a manifest.\n" +
			"It runs with your own permissions on the Project's configured LLM, counts against its daily token\n" +
			"limit and can take up to three minutes. Nothing is applied: standard output is only the manifest, so\n" +
			"it can be piped to `minerva apply -f -` after you review it. The summary, plan, UNSUPPORTED requests\n" +
			"and ASSUMPTIONS the AI made go to standard error. A manifest that fails the server's validation is\n" +
			"not printed and the command fails.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			requirements, err := readRequirements(file, f.IOStreams.In)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.AI.DesignArchitecture(cmd.Context(), project, environment, requirements)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			row := toDesignRow(resp)
			if format != cmdutil.FormatTable {
				if err := cmdutil.PrintOne(cmd.OutOrStdout(), format, row, nil); err != nil {
					return err
				}
			} else {
				printDesignReport(f.IOStreams.ErrOut, row)
				if row.Valid {
					fmt.Fprint(cmd.OutOrStdout(), row.ManifestYAML)
				}
			}
			if !row.Valid {
				return errors.New("the designed manifest failed validation; refine the requirements and try again")
			}
			return nil
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmdutil.AddOptionalEnvironmentFlag(cmd, f, &project, &environment, "Environment to design for (optional; the AI picks one if omitted)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "requirements file, or - for standard input")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func readRequirements(file string, stdin io.Reader) (string, error) {
	var r = stdin
	if file != "-" {
		fh, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer fh.Close()
		r = fh
	}
	data, err := io.ReadAll(io.LimitReader(r, maxRequirementsBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxRequirementsBytes {
		return "", fmt.Errorf("requirements are larger than %d bytes", maxRequirementsBytes)
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", errors.New("requirements are empty")
	}
	return string(data), nil
}

func toDesignRow(resp *aiv1.DesignArchitectureResult) designRow {
	row := designRow{
		Summary: resp.Summary, DesignNotes: resp.DesignNotes, ManifestYAML: resp.ManifestYaml,
		Unsupported: resp.Unsupported, Assumptions: resp.Assumptions, Valid: resp.Valid, Errors: resp.Errors,
	}
	for _, p := range resp.Plan {
		row.Plan = append(row.Plan, designPlanRow{Kind: p.Kind, Name: p.Name, Action: p.Action})
	}
	return row
}

func printDesignReport(out io.Writer, r designRow) {
	if r.Summary != "" {
		fmt.Fprintf(out, "SUMMARY\n  %s\n", r.Summary)
	}
	printList(out, "DESIGN NOTES", r.DesignNotes)
	if len(r.Plan) > 0 {
		fmt.Fprintln(out, "\nPLAN")
		for _, p := range r.Plan {
			fmt.Fprintf(out, "  %-8s %s/%s\n", p.Action, p.Kind, p.Name)
		}
	}
	printList(out, "UNSUPPORTED (not in the manifest)", r.Unsupported)
	printList(out, "ASSUMPTIONS (please confirm)", r.Assumptions)
	printList(out, "VALIDATION ERRORS", r.Errors)
	fmt.Fprintln(out)
}

func printList(out io.Writer, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s\n", title)
	for _, s := range items {
		fmt.Fprintf(out, "  - %s\n", s)
	}
}
