// Package orphanedresources implements `minerva-operator orphaned-resources
// list` (docs/design/operator-cli-sdk-design.md 6 章): the read-only list of Application
// Service CRDs whose Project or Environment no longer exists (ADR-0082 Decision
// 4), the CLI counterpart of Operator Console's Orphaned Resources screen. It
// never deletes: cleanup stays a manual operator decision.
package orphanedresources

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

var columns = []cmdutil.Column[*applicationv1.OrphanedResource]{
	{Header: "KIND", Value: func(r *applicationv1.OrphanedResource) string { return r.GetKind() }},
	{Header: "NAME", Value: func(r *applicationv1.OrphanedResource) string { return r.GetName() }},
	{Header: "CLUSTER", Value: func(r *applicationv1.OrphanedResource) string { return r.GetClusterId() }},
	{Header: "NAMESPACE", Value: func(r *applicationv1.OrphanedResource) string { return r.GetNamespace() }},
	{Header: "PROJECT_ID", Value: func(r *applicationv1.OrphanedResource) string { return r.GetProjectId() }},
	{Header: "ENVIRONMENT_ID", Value: func(r *applicationv1.OrphanedResource) string { return r.GetEnvironmentId() }},
	{Header: "MISSING", Value: missing},
	{Header: "CREATED_AT", Value: func(r *applicationv1.OrphanedResource) string { return cmdutil.FormatTime(r.GetCreateTime()) }},
}

// missing names which owner Project Service no longer has.
func missing(r *applicationv1.OrphanedResource) string {
	var owners []string
	if r.GetProjectMissing() {
		owners = append(owners, "project")
	}
	if r.GetEnvironmentMissing() {
		owners = append(owners, "environment")
	}
	return strings.Join(owners, ",")
}

// NewCommand builds `minerva-operator orphaned-resources ...`.
func NewCommand(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "orphaned-resources", Short: "Inspect Application Service CRDs whose Project or Environment is gone (ADR-0082)"}
	root.AddCommand(newListCommand(f))
	return root
}

func newListCommand(f *opfactory.Factory) *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List orphaned CRDs across every workload cluster (read-only; never deletes)",
		Long: "Runs the orphan check now (it lists every workload cluster, so it can take a while) and prints the CRDs " +
			"whose Project or Environment no longer exists or is deleted in Project Service. Per-kind totals and a " +
			"notice when the list was cut off go to stderr, so -o json/yaml output stays parseable. A failed check is " +
			"an error, never an empty list.",
		Args: cobra.NoArgs,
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

			resp, err := client.ApplicationPlatform.ListOrphanedResources(cmd.Context())
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			rows, err := filterKind(resp, kind)
			if err != nil {
				return err
			}
			if err := cmdutil.Print(cmd.OutOrStdout(), format, rows, columns); err != nil {
				return err
			}
			printSummary(f.IOStreams.ErrOut, resp)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "only list this kind (Environment, Application, Build, Release, ConfigRevision, Job); filters the server's capped list, so see the totals on stderr for the full count")
	return cmd
}

// filterKind keeps the rows of kind ("" keeps all). A kind the server did not
// report is an error, so a typo never reads as "no orphans of that kind".
func filterKind(resp *applicationv1.ListOrphanedResourcesResponse, kind string) ([]*applicationv1.OrphanedResource, error) {
	// Never nil: -o json prints "[]" rather than "null" when there are no orphans.
	rows := make([]*applicationv1.OrphanedResource, 0, len(resp.GetResources()))
	if kind == "" {
		return append(rows, resp.GetResources()...), nil
	}
	known := make([]string, 0, len(resp.GetCounts()))
	for _, c := range resp.GetCounts() {
		known = append(known, c.GetKind())
	}
	if !slices.Contains(known, kind) {
		return nil, fmt.Errorf("unknown kind %q; the server reports: %s", kind, strings.Join(known, ", "))
	}
	for _, r := range resp.GetResources() {
		if r.GetKind() == kind {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

// printSummary writes the complete per-kind totals and the truncation notice to
// stderr. The list is capped server-side; the totals never are.
func printSummary(errOut io.Writer, resp *applicationv1.ListOrphanedResourcesResponse) {
	totals := make([]string, 0, len(resp.GetCounts()))
	for _, c := range resp.GetCounts() {
		totals = append(totals, fmt.Sprintf("%s=%d", c.GetKind(), c.GetCount()))
	}
	fmt.Fprintf(errOut, "Totals: %s\n", strings.Join(totals, " "))
	if ids := resp.GetUnreachableClusterIds(); len(ids) > 0 {
		fmt.Fprintf(errOut, "warning: cluster %s could not be reached and was not checked; the list and totals cover only the other clusters\n", strings.Join(ids, ", "))
	}
	if resp.GetTruncated() {
		fmt.Fprintln(errOut, "warning: the list was truncated; there are more orphans than are listed (the totals above are complete)")
	}
}
