package domain

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/routing"
)

var domainColumns = []cmdutil.Column[*routingv1.CustomDomain]{
	{Header: "ID", Value: func(d *routingv1.CustomDomain) string { return d.CustomDomainId }},
	{Header: "HOSTNAME", Value: func(d *routingv1.CustomDomain) string { return d.Hostname }},
	{Header: "TARGET", Value: func(d *routingv1.CustomDomain) string { return targetID(d) }},
	{Header: "STATUS", Value: func(d *routingv1.CustomDomain) string { return cmdutil.StatusLabel(d.GetStatus()) }},
	{Header: "REASON", Value: func(d *routingv1.CustomDomain) string { return d.GetStatus().GetReason() }},
	{Header: "CERT_EXPIRES", Value: func(d *routingv1.CustomDomain) string { return cmdutil.FormatTime(d.CertificateExpireTime) }},
}

// targetID is the id of the Application or Function the domain serves; the
// id prefix (app-/fn-) tells which.
func targetID(d *routingv1.CustomDomain) string {
	if fn := d.GetFunctionId(); fn != "" {
		return fn
	}
	return d.GetApplicationId()
}

// printDetails writes what the owner needs to act on: the state, why it is
// not progressing, and the DNS records to publish. It follows the table
// format only; json/yaml callers get the whole resource instead.
func printDetails(out io.Writer, d *routingv1.CustomDomain) error {
	fmt.Fprintf(out, "\nStatus: %s\n", cmdutil.StatusLabel(d.GetStatus()))
	if r := cmdutil.StatusReason(d.GetStatus()); r != "" {
		fmt.Fprintf(out, "Reason: %s\n", r)
	}
	if c := d.LastCheck; c != nil {
		fmt.Fprintf(out, "Last check (%s):\n", cmdutil.FormatTime(c.CheckTime))
		fmt.Fprintf(out, "  TXT record: %s\n", okText(c.TxtOk, "ok", "missing or wrong"))
		fmt.Fprintf(out, "  routing target: %s\n", okText(c.TargetOk, "ok", "not pointing at the platform"))
		if c.CaaWarning {
			fmt.Fprintln(out, "  CAA: your CAA records do not allow the platform's certificate issuer")
		}
	}
	if len(d.DnsRecords) == 0 {
		return nil
	}
	fmt.Fprintln(out, "\nPublish these DNS records at your DNS provider:")
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TYPE\tNAME\tVALUE")
	for _, r := range d.DnsRecords {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Type, r.Name, r.Value)
	}
	return tw.Flush()
}

func okText(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

// printDomain prints d in the requested format; the table form is followed by
// printDetails.
func printDomain(cmd *cobra.Command, d *routingv1.CustomDomain) error {
	format, err := cmdutil.OutputFormat(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if err := cmdutil.PrintOne(out, format, d, domainColumns); err != nil {
		return err
	}
	if format != cmdutil.FormatTable {
		return nil
	}
	return printDetails(out, d)
}

func newAddCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application, function string
	var task string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "add <hostname>",
		Short: "Claim a hostname for a web Application or a Function and show the DNS records to publish",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			req := &routingv1.CreateCustomDomainRequest{ProjectId: project, EnvironmentId: environment, Hostname: args[0], TaskId: task}
			if function != "" {
				functionID, err := cmdutil.ResolveFunction(cmd.Context(), client.Function, project, environment, function)
				if err != nil {
					return err
				}
				req.Target = &routingv1.CreateCustomDomainRequest_FunctionId{FunctionId: functionID}
			} else {
				applicationID, err := cmdutil.ResolveApplication(cmd.Context(), client.Application, project, environment, application)
				if err != nil {
					return err
				}
				req.Target = &routingv1.CreateCustomDomainRequest_ApplicationId{ApplicationId: applicationID}
			}
			d, err := client.Routing.CreateCustomDomain(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait {
				return printDomain(cmd, d)
			}
			// The records must be on screen while waiting: the domain cannot
			// progress until they are published.
			if err := printDetails(cmd.ErrOrStderr(), d); err != nil {
				return err
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := client.Routing.WaitCustomDomain(ctx, project, d.CustomDomainId, 0)
			if err != nil {
				return errors.Join(cmdutil.PrintDocument(cmd, d), fmt.Errorf("waiting for domain %s: %w", d.Hostname, err))
			}
			if err := printDomain(cmd, done); err != nil {
				return err
			}
			return cmdutil.CheckReady("domain", d.Hostname, done.GetStatus())
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&application, "application", "", "web Application (name or id) that serves the domain (this or --function)")
	cmd.Flags().StringVar(&function, "function", "", "Function (name or id) that serves the domain (this or --application)")
	cmd.MarkFlagsOneRequired("application", "function")
	cmd.MarkFlagsMutuallyExclusive("application", "function")
	cmd.Flags().StringVar(&task, "task", "", "id of the Task that owns the domain and deletes it when it ends")
	wait.Add(cmd, "the domain to be active (publish the DNS records meanwhile)")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show a custom domain, its last DNS check and the records to publish",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			d, err := client.Routing.GetCustomDomain(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printDomain(cmd, d)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, application, function, hostname string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List a Project's custom domains",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Routing.ListCustomDomains(cmd.Context(), project, routing.DomainFilter{EnvironmentID: environment, ApplicationID: application, FunctionID: function, Hostname: hostname}), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, domainColumns)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmdutil.AddOptionalEnvironmentFlag(cmd, f, &project, &environment, "only domains of this Environment")
	cmd.Flags().StringVar(&application, "application", "", "only domains of this Application")
	cmd.Flags().StringVar(&function, "function", "", "only domains of this Function")
	cmd.MarkFlagsMutuallyExclusive("application", "function")
	cmd.Flags().StringVar(&hostname, "hostname", "", "only the domain with this hostname")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newVerifyCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "verify <id>",
		Short: "Re-check a domain's DNS records now instead of waiting for the next check",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			d, err := client.Routing.VerifyCustomDomain(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printDomain(cmd, d)
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a custom domain and stop serving it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete custom domain %q? It stops being served immediately.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			d, err := client.Routing.DeleteCustomDomain(cmd.Context(), project, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, d, "Deleted custom domain %s.\n", args[0])
		},
	}
	cmdutil.AddProjectFlag(cmd, f, &project)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
