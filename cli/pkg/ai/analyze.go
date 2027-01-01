package ai

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	sdkai "github.com/lon9/minerva/sdk/go/ai"
)

type statusRow struct {
	Available  bool   `json:"available" yaml:"available"`
	Source     string `json:"source,omitempty" yaml:"source,omitempty"`
	Provider   string `json:"provider,omitempty" yaml:"provider,omitempty"`
	FastModel  string `json:"fastModel,omitempty" yaml:"fastModel,omitempty"`
	SmartModel string `json:"smartModel,omitempty" yaml:"smartModel,omitempty"`
}

var statusColumns = []cmdutil.Column[statusRow]{
	{Header: "AVAILABLE", Value: func(r statusRow) string { return fmt.Sprint(r.Available) }},
	{Header: "SOURCE", Value: func(r statusRow) string { return r.Source }},
	{Header: "PROVIDER", Value: func(r statusRow) string { return r.Provider }},
	{Header: "FAST MODEL", Value: func(r statusRow) string { return r.FastModel }},
	{Header: "SMART MODEL", Value: func(r statusRow) string { return r.SmartModel }},
}

func newStatusCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether AI features are available for a Project and which credential they use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.AI.GetEffectiveCredential(cmd.Context(), project)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			row := statusRow{Available: resp.Available}
			if resp.Available {
				row.Source = scopeName(resp.SourceScope)
				row.Provider = providerName(resp.Provider)
				row.FastModel = resp.FastModel
				row.SmartModel = resp.SmartModel
			}
			return cmdutil.PrintOne(cmd.OutOrStdout(), format, row, statusColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

type evidenceRow struct {
	Source  string `json:"source" yaml:"source"`
	Excerpt string `json:"excerpt" yaml:"excerpt"`
}

type analysisRow struct {
	Summary       string        `json:"summary" yaml:"summary"`
	ProbableCause string        `json:"probableCause" yaml:"probableCause"`
	Evidence      []evidenceRow `json:"evidence" yaml:"evidence"`
	Suggestions   []string      `json:"suggestions" yaml:"suggestions"`
}

func newAnalyzeCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, build, release, application string
	cmd := &cobra.Command{
		Use:   "analyze",
		Short: "Ask the AI to find the cause of a failed Build, Release or Application",
		Long: "Investigate a failed deployment with read-only tools and print a diagnosis. It runs with your own\n" +
			"permissions on the Project's configured LLM, which counts against its daily token limit and can take\n" +
			"up to two minutes. EVIDENCE is quoted from what the tools actually returned; PROBABLE CAUSE is a\n" +
			"hypothesis built on it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			target, err := pickTarget(build, release, application)
			if err != nil {
				return err
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			resp, err := client.AI.AnalyzeFailure(cmd.Context(), project, environment, target)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			row := analysisRow{Summary: resp.Summary, ProbableCause: resp.ProbableCause, Suggestions: resp.Suggestions}
			for _, e := range resp.Evidence {
				row.Evidence = append(row.Evidence, evidenceRow{Source: e.Source, Excerpt: e.Excerpt})
			}
			if format != cmdutil.FormatTable {
				return cmdutil.PrintOne(cmd.OutOrStdout(), format, row, nil)
			}
			printAnalysis(cmd, row)
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&build, "build", "", "Build ID to investigate")
	cmd.Flags().StringVar(&release, "release", "", "Release ID to investigate")
	cmd.Flags().StringVar(&application, "application", "", "Application ID to investigate")
	return cmd
}

func pickTarget(build, release, application string) (sdkai.FailureTarget, error) {
	var picked []sdkai.FailureTarget
	if build != "" {
		picked = append(picked, sdkai.BuildTarget(build))
	}
	if release != "" {
		picked = append(picked, sdkai.ReleaseTarget(release))
	}
	if application != "" {
		picked = append(picked, sdkai.ApplicationTarget(application))
	}
	if len(picked) != 1 {
		return sdkai.FailureTarget{}, errors.New("exactly one of --build, --release or --application is required")
	}
	return picked[0], nil
}

func printAnalysis(cmd *cobra.Command, r analysisRow) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "SUMMARY\n  %s\n\nPROBABLE CAUSE\n  %s\n", r.Summary, r.ProbableCause)
	if len(r.Evidence) > 0 {
		fmt.Fprintln(out, "\nEVIDENCE")
		for _, e := range r.Evidence {
			fmt.Fprintf(out, "  [%s]\n    %s\n", e.Source, e.Excerpt)
		}
	}
	if len(r.Suggestions) > 0 {
		fmt.Fprintln(out, "\nSUGGESTIONS")
		for _, s := range r.Suggestions {
			fmt.Fprintf(out, "  - %s\n", s)
		}
	}
}
