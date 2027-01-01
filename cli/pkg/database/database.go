package database

import (
	"context"
	"fmt"
	"iter"
	"regexp"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	sdkdatabase "github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/status"
)

// resolveDatabaseRef is resolveDatabase for a command that opens its own
// client later: it connects only to look the name up, and not at all for an id.
func resolveDatabaseRef(cmd *cobra.Command, f *cmdutil.Factory, project, environment, ref string) (string, error) {
	if _, err := uuid.Parse(ref); err == nil {
		return ref, nil
	}
	client, err := f.Client(cmd.Context())
	if err != nil {
		return "", err
	}
	defer client.Close()
	id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, ref)
	if err != nil {
		return "", cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	return id, nil
}

// databaseID is the form of a Database id (pkg/workloadid, which this Apache-2.0 code must not
// import; LICENSING.md).
var databaseID = regexp.MustCompile(`^db-[a-z0-9]{10}$`)

// resolveRestoreSource is resolveDatabaseRef that also takes an id no listing of the Environment
// has: a deleted Database (restorable for 7 days, ADR-0118) or one of another Environment of the
// Project. The server knows both, and reports an id that is neither.
func resolveRestoreSource(cmd *cobra.Command, f *cmdutil.Factory, project, environment, ref string) (string, error) {
	id, err := resolveDatabaseRef(cmd, f, project, environment, ref)
	if err != nil && databaseID.MatchString(ref) {
		return ref, nil
	}
	return id, err
}

// resolveDatabase turns a Database name or id into its id.
func resolveDatabase(ctx context.Context, c *sdkdatabase.Client, project, environment, ref string) (string, error) {
	return cmdutil.ResolveRef("Database", ref,
		func() iter.Seq2[*databasev1.Database, error] { return c.ListDatabases(ctx, project, environment) },
		(*databasev1.Database).GetDatabaseId, (*databasev1.Database).GetName)
}

var databaseColumns = []cmdutil.Column[*databasev1.Database]{
	{Header: "ID", Value: func(d *databasev1.Database) string { return d.DatabaseId }},
	{Header: "NAME", Value: func(d *databasev1.Database) string { return d.Name }},
	{Header: "DISPLAY_NAME", Value: func(d *databasev1.Database) string { return d.DisplayName }},
	{Header: "VERSION", Value: func(d *databasev1.Database) string { return d.Version }},
	{Header: "PLAN", Value: func(d *databasev1.Database) string { return planName(d.Plan) }},
	{Header: "STORAGE_GB", Value: func(d *databasev1.Database) string { return strconv.Itoa(int(d.StorageGb)) }},
	{Header: "HA", Value: func(d *databasev1.Database) string { return strconv.FormatBool(d.HighAvailability) }},
	{Header: "STATUS", Value: func(d *databasev1.Database) string { return status.Label(d.GetStatus().GetPhase()) }},
	{Header: "REASON", Value: func(d *databasev1.Database) string { return d.GetStatus().GetReason() }},
	{Header: "ENDPOINT", Value: endpoint},
	{Header: "CREATED_AT", Value: func(d *databasev1.Database) string { return cmdutil.FormatTime(d.CreateTime) }},
}

func endpoint(d *databasev1.Database) string {
	e := d.GetStatus().GetEndpoint()
	if e == nil || e.Host == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", e.Host, e.Port)
}

func printDatabases(cmd *cobra.Command, dbs []*databasev1.Database) error {
	return cmdutil.PrintOutput(cmd, dbs, databaseColumns)
}

// createFlags are the flags shared by `create` and `restore`.
type createFlags struct {
	name, displayName, plan, version string
	storageGB                        int32
	highAvailability                 bool
	deletionProtection               bool
	extensions                       []string
}

func (c *createFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&c.name, "name", "", "unique name in the Environment (required): a DNS-1035 label of at most 40 characters; immutable")
	cmd.Flags().StringVar(&c.displayName, "display-name", "", "human-readable name (defaults to --name)")
	cmd.Flags().StringVar(&c.plan, "plan", "", "size: nano, small or medium (required)")
	cmd.Flags().Int32Var(&c.storageGB, "storage-gb", 0, "volume size in GB, up to the plan's cap (required)")
	cmd.Flags().StringVar(&c.version, "version", "", "PostgreSQL major version: 16, 17, 18 or 19 (default 17; a restore keeps the source's)")
	cmd.Flags().BoolVar(&c.highAvailability, "high-availability", false, "run three instances with one synchronous replica")
	cmd.Flags().BoolVar(&c.deletionProtection, "deletion-protection", true, "refuse deletion until cleared (default true; pass =false to allow delete)")
	cmd.Flags().StringSliceVar(&c.extensions, "extension", nil, "PostgreSQL extension for the platform to enable (repeatable): vector (pgvector); it cannot be removed later")
	cmd.MarkFlagRequired("name")
	cmd.MarkFlagRequired("plan")
	cmd.MarkFlagRequired("storage-gb")
}

func (c *createFlags) request(cmd *cobra.Command, project, environment string) (*databasev1.CreateDatabaseRequest, error) {
	plan, err := parsePlan(c.plan)
	if err != nil {
		return nil, err
	}
	req := &databasev1.CreateDatabaseRequest{
		ProjectId: project, EnvironmentId: environment, Name: c.name, DisplayName: c.displayName,
		Version: c.version, Plan: plan, StorageGb: c.storageGB, HighAvailability: c.highAvailability,
		Extensions: c.extensions,
	}
	if cmd.Flags().Changed("deletion-protection") {
		req.DeletionProtection = &c.deletionProtection
	}
	return req, nil
}

func runCreate(f *cmdutil.Factory, cmd *cobra.Command, req *databasev1.CreateDatabaseRequest, wait *cmdutil.WaitFlags) error {
	client, err := f.Client(cmd.Context())
	if err != nil {
		return err
	}
	defer client.Close()

	db, err := client.Database.CreateDatabase(cmd.Context(), req)
	if err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	if !wait.Wait || !cmdutil.Structured(cmd) {
		if err := cmdutil.PrintOutputOne(cmd, db, databaseColumns); err != nil || !wait.Wait {
			return err
		}
	}
	ctx, cancel := wait.Context(cmd.Context())
	defer cancel()
	done, err := cmdutil.AwaitResult(cmd, db, func() (*databasev1.Database, error) {
		return client.Database.WaitDatabase(ctx, req.ProjectId, req.EnvironmentId, db.DatabaseId, 0)
	})
	if err != nil {
		return fmt.Errorf("waiting for Database %s: %w", db.DatabaseId, err)
	}
	if st := sdkdatabase.ResourceStatus(done); !status.Available(st) {
		return fmt.Errorf("database %s did not become available (%s)", db.DatabaseId, status.Summary(st))
	}
	fmt.Fprintf(cmdutil.Notes(cmd), "Database %s is available.\n", db.DatabaseId)
	return nil
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var flags createFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Database (provisioning continues in the background)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := flags.request(cmd, project, environment)
			if err != nil {
				return err
			}
			return runCreate(f, cmd, req, &wait)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	flags.register(cmd)
	wait.Add(cmd, "the Database to become available")
	return cmd
}

func newRestoreCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, targetTime string
	var flags createFlags
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "restore <source-name-or-id>",
		Short: "Create a new Database from another Database's backups (point-in-time recovery)",
		Long: "Create a new Database seeded from the backups of <source-name-or-id>, which must be in the same Project.\n" +
			"A deleted Database, for 7 days, and one of another Environment are given by id.\n" +
			"The new Database runs the source's PostgreSQL major version and gets at least its storage. Without\n" +
			"--target-time it restores to the latest point; see `restore-points` for the window.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := flags.request(cmd, project, environment)
			if err != nil {
				return err
			}
			sourceID, err := resolveRestoreSource(cmd, f, project, environment, args[0])
			if err != nil {
				return err
			}
			req.RestoreFrom = &databasev1.RestoreFrom{DatabaseId: sourceID}
			if targetTime != "" {
				t, err := time.Parse(time.RFC3339, targetTime)
				if err != nil {
					return fmt.Errorf("invalid --target-time %q: want an RFC 3339 timestamp such as 2026-10-05T12:00:00Z", targetTime)
				}
				req.RestoreFrom.TargetTime = timestamppb.New(t)
			}
			return runCreate(f, cmd, req, &wait)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	flags.register(cmd)
	wait.Add(cmd, "the new Database to become available")
	cmd.Flags().StringVar(&targetTime, "target-time", "", "RFC 3339 point in time to recover to (default: the latest)")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a Database",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			db, err := client.Database.GetDatabase(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, db, databaseColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Databases in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Database.ListDatabases(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printDatabases(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

// updateField maps one `update` flag to its field mask path.
type updateField struct {
	flag, path string
	set        func(*databasev1.Database, *cobra.Command) error
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, displayName, version, plan string
	var storageGB int32
	var highAvailability, deletionProtection bool
	var extensions []string
	// Order is the order the mask paths are sent in.
	fields := []updateField{
		{"display-name", "display_name", func(d *databasev1.Database, _ *cobra.Command) error { d.DisplayName = displayName; return nil }},
		{"version", "version", func(d *databasev1.Database, _ *cobra.Command) error { d.Version = version; return nil }},
		{"plan", "plan", func(d *databasev1.Database, _ *cobra.Command) error {
			p, err := parsePlan(plan)
			d.Plan = p
			return err
		}},
		{"storage-gb", "storage_gb", func(d *databasev1.Database, _ *cobra.Command) error { d.StorageGb = storageGB; return nil }},
		{"high-availability", "high_availability", func(d *databasev1.Database, _ *cobra.Command) error {
			d.HighAvailability = highAvailability
			return nil
		}},
		{"deletion-protection", "deletion_protection", func(d *databasev1.Database, _ *cobra.Command) error {
			d.DeletionProtection = deletionProtection
			return nil
		}},
		{"extension", "extensions", func(d *databasev1.Database, _ *cobra.Command) error { d.Extensions = extensions; return nil }},
	}
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a Database's display name, version, plan, storage, HA, deletion protection or extensions",
		Long: "Change only the settings whose flags are given. Storage can only grow, the version can only go up (a major\n" +
			"upgrade needs a successful backup first) and the plan must allow the storage. Use `stop` and `start` to hibernate.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db := &databasev1.Database{}
			mask := &fieldmaskpb.FieldMask{}
			for _, fl := range fields {
				if !cmd.Flags().Changed(fl.flag) {
					continue
				}
				if err := fl.set(db, cmd); err != nil {
					return err
				}
				mask.Paths = append(mask.Paths, fl.path)
			}
			if len(mask.Paths) == 0 {
				return fmt.Errorf("no setting flag given: nothing to update")
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			var updated *databasev1.Database
			err = cmdutil.RetryOnStale(cmd.Context(), func() error {
				current, err := client.Database.GetDatabase(cmd.Context(), project, environment, id)
				if err != nil {
					return err
				}
				db.Etag = current.Etag
				updated, err = client.Database.UpdateDatabase(cmd.Context(), &databasev1.UpdateDatabaseRequest{
					ProjectId: project, EnvironmentId: environment, DatabaseId: id, Resource: db, UpdateMask: mask,
				})
				return err
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, updated, databaseColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&displayName, "display-name", "", "new display name (the name cannot be changed)")
	cmd.Flags().StringVar(&version, "version", "", "PostgreSQL major version to upgrade to")
	cmd.Flags().StringVar(&plan, "plan", "", "new plan: nano, small or medium")
	cmd.Flags().Int32Var(&storageGB, "storage-gb", 0, "new volume size in GB (can only grow)")
	cmd.Flags().BoolVar(&highAvailability, "high-availability", false, "run three instances with one synchronous replica")
	cmd.Flags().BoolVar(&deletionProtection, "deletion-protection", true, "refuse deletion until cleared")
	cmd.Flags().StringSliceVar(&extensions, "extension", nil, "PostgreSQL extensions for the platform to enable, as the full list (repeatable): vector (pgvector); an enabled one cannot be removed")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a Database and its data (clear deletion protection first)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete Database %q? Its data and volumes are removed; what was backed up can be restored for 7 days.", args[0]))
			if err != nil {
				return err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil
			}
			resp, err := client.Database.DeleteDatabase(cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if err := cmdutil.PrintResult(cmd, resp, "Deleted Database %s.\n", args[0]); err != nil {
				return err
			}
			if revs := resp.GetReferencingConfigRevisions(); len(revs) > 0 {
				fmt.Fprintf(out, "These ConfigRevisions still reference it, and a Pod that pins one will fail to start: %s\n", joinNames(revs))
			}
			fmt.Fprintf(out, "If it had a backup, it can be restored for 7 days, by its id: minerva databases restore %s --name <new> --plan <plan> --storage-gb <gb>\n", id)
			return wait.Gone(cmd, "Database", args[0], func(ctx context.Context) error {
				return client.Database.WaitDatabaseDeleted(ctx, project, environment, id, 0)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	wait.Add(cmd, "the Database to be gone")
	return cmd
}

func newStopCommand(f *cmdutil.Factory) *cobra.Command {
	return newPowerCommand(f, "stop", "Hibernate a Database: Pods are removed, volumes and data stay", (*sdkdatabase.Client).StopDatabase)
}

func newStartCommand(f *cmdutil.Factory) *cobra.Command {
	return newPowerCommand(f, "start", "Resume a stopped Database", (*sdkdatabase.Client).StartDatabase)
}

// newPowerCommand builds `stop` and `start`, which differ only in the RPC they call.
func newPowerCommand(f *cmdutil.Factory, use, short string,
	call func(*sdkdatabase.Client, context.Context, string, string, string) (*databasev1.Database, error),
) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   use + " <name-or-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			id, err := resolveDatabase(cmd.Context(), client.Database, project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			db, err := call(client.Database, cmd.Context(), project, environment, id)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutputOne(cmd, db, databaseColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

func joinNames(names []string) string { return strings.Join(names, ", ") }
