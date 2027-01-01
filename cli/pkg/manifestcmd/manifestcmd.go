// Package manifestcmd implements `minerva plan` and `minerva apply`, the
// declarative apply commands of ADR-0130. The planning and writing logic lives
// in sdk/go/manifest; this package owns files, flags, prompts and output.
package manifestcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/sdk/go/manifest"
)

// Backend is what plan and apply talk to; tests substitute fakes.
type Backend struct {
	Lookup   manifest.Lookup
	Finder   manifest.Finder
	Executor manifest.Executor
}

type backendFunc func(ctx context.Context) (Backend, func(), error)

// forceInteractive lets tests exercise the confirmation prompt, which is
// otherwise skipped when stdin is not a terminal.
var forceInteractive bool

// NewPlanCommand returns `minerva plan`.
func NewPlanCommand(f *cmdutil.Factory) *cobra.Command { return newPlanCommand(f, clientBackend(f)) }

// NewApplyCommand returns `minerva apply`.
func NewApplyCommand(f *cmdutil.Factory) *cobra.Command { return newApplyCommand(f, clientBackend(f)) }

func clientBackend(f *cmdutil.Factory) backendFunc {
	return func(ctx context.Context) (Backend, func(), error) {
		c, err := f.Client(ctx)
		if err != nil {
			return Backend{}, nil, err
		}
		return Backend{
			Lookup: manifest.ProjectLookup{Client: c.Project},
			Finder: manifest.ClientFinder{
				Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
				PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret, Build: c.Build, Release: c.Release, IAM: c.IAM, Workspace: c.Workspace,
			},
			Executor: manifest.ClientExecutor{
				Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
				PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret, Build: c.Build, Releases: c.Release, IAM: c.IAM,
			},
		}, func() { _ = c.Close() }, nil
	}
}

type sourceFlags struct {
	file        string
	project     string
	environment string
	manager     string
	adopt       bool
	prune       bool
	forcePrune  bool
	// pruneEnvironments also prunes Environments (needs prune).
	pruneEnvironments bool
}

func (s *sourceFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&s.file, "file", "f", "", "manifest file, or - for stdin (required)")
	cmd.Flags().StringVar(&s.project, "project", "", "Project id or name; overrides metadata.project")
	cmd.Flags().StringVar(&s.environment, "environment", "", "Environment name; overrides metadata.environment")
	cmd.Flags().StringVar(&s.manager, "manager", "", "identifier recorded on the resources apply manages (default: one per Project)")
	cmd.Flags().BoolVar(&s.prune, "prune", false, "also delete the resources this manager marked that the manifest no longer declares (not Environments, unless --prune-environments, or Configs)")
	cmd.Flags().BoolVar(&s.pruneEnvironments, "prune-environments", false, "with --prune, also delete Environments this manager marked that the manifest does not declare or use; refused while one holds resources the manager does not own")
	cmd.Flags().BoolVar(&s.forcePrune, "force-prune", false, "allow --prune to delete more than half of the resources the manager owns")
	cmd.Flags().BoolVar(&s.adopt, "adopt", false, "also record the manager on existing resources that carry none")
}

// marking resolves the manager of rs: --manager, else one per Project.
func (s *sourceFlags) marking(rs []manifest.Resolved) (manifest.Marking, error) {
	manager := s.manager
	if manager == "" {
		var err error
		if manager, err = manifest.DefaultManager(rs); err != nil {
			return manifest.Marking{}, err
		}
	}
	return manifest.Marking{Manager: manager, Adopt: s.adopt}, nil
}

// load reads, orders and resolves the manifest against the backend.
func (s *sourceFlags) load(ctx context.Context, in io.Reader, lk manifest.Lookup) ([]manifest.Resolved, error) {
	if s.pruneEnvironments && !s.prune {
		return nil, errors.New("--prune-environments needs --prune")
	}
	if s.file == "" {
		return nil, errors.New("manifest required: pass -f <file> (or -f - for stdin)")
	}
	r := in
	if s.file != "-" {
		fh, err := os.Open(s.file)
		if err != nil {
			return nil, err
		}
		defer fh.Close()
		r = fh
	}
	resources, err := manifest.Parse(r)
	if err != nil {
		return nil, err
	}
	ordered, err := manifest.Order(resources)
	if err != nil {
		return nil, err
	}
	return manifest.Resolve(ctx, lk, ordered, manifest.Scope{Project: s.project, Environment: s.environment})
}

func newPlanCommand(f *cmdutil.Factory, newBackend backendFunc) *cobra.Command {
	var src sourceFlags
	cmd := &cobra.Command{
		Use:   "plan -f <manifest>",
		Short: "Show what apply would change, without changing anything",
		Long: "Compare the resources declared in a manifest with the ones that exist and print the difference.\n" +
			"Nothing is written. A Config's secrets are compared by the names and versions it references.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format, err := planFormat(cmd)
			if err != nil {
				return err
			}
			plan, _, done, err := buildPlan(cmd, f, newBackend, &src)
			if err != nil {
				return err
			}
			defer done()
			return writePlan(cmd.OutOrStdout(), format, plan)
		},
	}
	src.add(cmd)
	return cmd
}

func planFormat(cmd *cobra.Command) (cmdutil.Format, error) {
	format, err := cmdutil.OutputFormat(cmd)
	if err != nil {
		return "", err
	}
	if format == cmdutil.FormatYAML {
		return "", errors.New("--output yaml is not supported here (want table or json)")
	}
	return format, nil
}

func writePlan(w io.Writer, format cmdutil.Format, plan manifest.Plan) error {
	if format == cmdutil.FormatJSON {
		return plan.WriteJSON(w)
	}
	return writeTable(w, plan)
}

// shellSafeName is a name that can be pasted into a command as it is.
var shellSafeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// writeTable prints the plan for a person, with the commands that give a new
// Secret its value.
func writeTable(w io.Writer, plan manifest.Plan) error {
	if err := plan.WriteTable(w); err != nil {
		return err
	}
	for _, s := range plan.EmptySecrets() {
		if !shellSafeName.MatchString(s.Name) || !shellSafeName.MatchString(s.ProjectID) {
			continue
		}
		if _, err := fmt.Fprintf(w, "To add a value: minerva secrets versions add %s --project %s --data-file -\n", s.Name, s.ProjectID); err != nil {
			return err
		}
	}
	return nil
}

// buildPlan loads the manifest and plans it. The returned func releases the
// backend and must be called when the caller is done with it.
func buildPlan(cmd *cobra.Command, f *cmdutil.Factory, newBackend backendFunc, src *sourceFlags) (manifest.Plan, planned, func(), error) {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	b, closeBackend, err := newBackend(ctx)
	if err != nil {
		return manifest.Plan{}, planned{}, nil, cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	fail := func(err error) (manifest.Plan, planned, func(), error) {
		closeBackend()
		return manifest.Plan{}, planned{}, nil, cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	rs, err := src.load(ctx, f.IOStreams.In, b.Lookup)
	if err != nil {
		return fail(err)
	}
	mark, err := src.marking(rs)
	if err != nil {
		return fail(err)
	}
	plan, err := manifest.BuildPlan(ctx, b.Finder, rs, mark)
	if err != nil {
		return fail(err)
	}
	p := planned{backend: b, resolved: rs, marking: mark}
	if src.prune {
		pp, err := manifest.BuildPrune(ctx, b.Finder, rs, mark, manifest.PruneOptions{Environments: src.pruneEnvironments})
		if err != nil {
			return fail(err)
		}
		plan = plan.WithPrune(pp)
		if p.pruneErr = pp.CheckLimit(src.forcePrune); p.pruneErr != nil {
			plan.Notes = append(plan.Notes, p.pruneErr.Error())
		}
	}
	return plan, p, closeBackend, nil
}

type planned struct {
	// pruneErr is set when --prune would delete too much; apply stops on it.
	pruneErr error
	backend  Backend
	resolved []manifest.Resolved
	marking  manifest.Marking
}

func newApplyCommand(f *cmdutil.Factory, newBackend backendFunc) *cobra.Command {
	var (
		src          sourceFlags
		yes          bool
		allowReplace bool
		waitTimeout  time.Duration
	)
	cmd := &cobra.Command{
		Use:   "apply -f <manifest>",
		Short: "Create and update the resources a manifest declares",
		Long: "Plan the manifest, show the plan, ask for confirmation, then apply it in dependency order.\n" +
			"A change to an immutable field needs --allow-replace (delete and recreate); replacing a Database, KVStore, Topic,\n" +
			"Subscription, Bucket or Secret also needs the resource name typed again, because its stored data is lost.\n" +
			"--prune also deletes the resources this manager marked that the manifest no longer declares: CustomDomains, Jobs,\n" +
			"Applications, Functions, Subscriptions, Topics, Databases, KVStores, Buckets and Secrets (never Configs). With --prune-environments it also\n" +
			"deletes Environments the manager marked that the manifest does not declare or use, and everything marked inside them;\n" +
			"an Environment that holds a resource the manager does not own is refused, as is one that holds any Workspace.\n" +
			"Deleting stored data (Subscription, Topic, Database, KVStore, Bucket, Secret) or an Environment needs the resource name typed again; --yes does not skip it.\n" +
			"A Secret is declared without its value; add one with `minerva secrets versions add`. A deleted Secret can be restored for 7 days.\n" +
			"A failure stops the run; earlier changes are kept, never rolled back. Rerun to converge.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format, err := planFormat(cmd)
			if err != nil {
				return err
			}
			plan, p, done, err := buildPlan(cmd, f, newBackend, &src)
			if err != nil {
				return err
			}
			defer done()

			// A JSON run keeps stdout parseable: the human plan goes to stderr.
			planOut := cmd.OutOrStdout()
			if format == cmdutil.FormatJSON {
				planOut = cmd.ErrOrStderr()
			}
			if err := writeTable(planOut, plan); err != nil {
				return err
			}
			if p.pruneErr != nil {
				return cmdutil.FriendlyError(p.pruneErr, cmdutil.Verbose(cmd))
			}
			if !plan.HasChanges() {
				fmt.Fprintln(planOut, "Everything is up to date; nothing to apply.")
				return nil
			}
			if err := authorize(cmd, f, plan, allowReplace, yes); err != nil {
				return err
			}

			opts := manifest.ApplyOptions{Marking: p.marking, AllowReplace: allowReplace, Prune: src.prune, PruneEnvironments: src.pruneEnvironments, ForcePrune: src.forcePrune, WaitTimeout: waitTimeout}
			opts.ConfirmPlan = manifest.SameGrants(plan)
			result, applyErr := manifest.Apply(cmd.Context(), p.backend.Finder, p.backend.Executor, p.resolved, opts)
			if err := writeResult(cmd.OutOrStdout(), format, result); err != nil {
				return err
			}
			if applyErr != nil {
				return cmdutil.FriendlyError(applyErr, cmdutil.Verbose(cmd))
			}
			return incomplete(result)
		},
	}
	src.add(cmd)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	cmd.Flags().BoolVar(&allowReplace, "allow-replace", false, "permit deleting and recreating a resource whose immutable field changed")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", manifest.DefaultWaitTimeout, "how long to wait for each dependency to become ACTIVE")
	return cmd
}

// authorize enforces the replacement rules and the confirmation before any write.
func authorize(cmd *cobra.Command, f *cmdutil.Factory, plan manifest.Plan, allowReplace, yes bool) error {
	var replacing []manifest.Entry
	for _, e := range plan.Entries {
		if e.Change.Action == manifest.ActionReplace {
			replacing = append(replacing, e)
		}
	}
	if len(replacing) > 0 && !allowReplace {
		names := make([]string, len(replacing))
		for i, e := range replacing {
			names[i] = fmt.Sprintf("%s %s", e.Resolved.Kind, e.Resolved.Metadata.Name)
		}
		return fmt.Errorf("immutable fields changed on %s; rerun with --allow-replace to delete and recreate", strings.Join(names, ", "))
	}

	// Typing the name is not skipped by --yes: it guards against data loss.
	in := bufio.NewReader(f.IOStreams.In)
	for _, e := range replacing {
		if err := confirmName(cmd, in, "Replacing", e.Resolved); err != nil {
			return errors.New("replacement cancelled: the name did not match")
		}
	}
	for _, d := range plan.Prune {
		if err := confirmName(cmd, in, "Pruning", d.Resolved); err != nil {
			return errors.New("prune cancelled: the name did not match")
		}
	}

	ok, err := cmdutil.Confirm(in, cmd.ErrOrStderr(), forceInteractive || f.IsInteractive(), yes, "Apply these changes?")
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("apply cancelled")
	}
	return nil
}

// confirmName asks for the name of a data-bearing resource that is about to be
// deleted and returns an error unless it is typed back exactly. Other kinds
// pass without a prompt.
func confirmName(cmd *cobra.Command, in *bufio.Reader, verb string, res manifest.Resolved) error {
	if !res.Kind.DeleteNeedsName() {
		return nil
	}
	name := res.Metadata.Name
	what := "its stored data"
	if res.Kind == manifest.KindEnvironment {
		what = "everything inside it, including Config and stored data"
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "%s %s %q deletes %s. Type the name to confirm: ", verb, res.Kind, name, what)
	line, err := in.ReadString('\n')
	if err != nil && line == "" || strings.TrimSpace(line) != name {
		return errors.New("name did not match")
	}
	return nil
}

func writeResult(w io.Writer, format cmdutil.Format, r manifest.Result) error {
	if format == cmdutil.FormatJSON {
		type row struct {
			Kind        manifest.Kind   `json:"kind"`
			Name        string          `json:"name"`
			Environment string          `json:"environment,omitempty"`
			Status      manifest.Status `json:"status"`
			Message     string          `json:"message,omitempty"`
			Error       string          `json:"error,omitempty"`
		}
		rows := make([]row, 0, len(r.Outcomes))
		for _, o := range r.Outcomes {
			x := row{Kind: o.Kind, Name: o.Name, Environment: o.Environment, Status: o.Status, Message: o.Message}
			if o.Err != nil {
				x.Error = o.Err.Error()
			}
			rows = append(rows, x)
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Outcomes []row `json:"outcomes"`
		}{rows})
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "KIND\tNAME\tENVIRONMENT\tSTATUS")
	for _, o := range r.Outcomes {
		status := string(o.Status)
		if o.Message != "" {
			status += ": " + o.Message
		}
		if o.Err != nil {
			status += ": " + o.Err.Error()
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", o.Kind, o.Name, o.Environment, status)
	}
	return tw.Flush()
}

// incomplete turns a run that stopped early into a non-zero exit. A trailing
// pending resource (e.g. a CustomDomain waiting for DNS) is a normal end.
func incomplete(r manifest.Result) error {
	for _, o := range r.Outcomes {
		if o.Status == manifest.StatusSkipped {
			return errors.New("apply stopped before finishing; rerun to converge")
		}
	}
	return nil
}
