package kv

import (
	"context"
	"fmt"
	"iter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	sdkkv "github.com/lon9/minerva/sdk/go/kv"
	"github.com/lon9/minerva/sdk/go/status"
)

// contentsLostNote is appended to every confirmation of an action that restarts or removes the
// Valkey Pod: nothing is persisted, so the keys go with it.
const contentsLostNote = " All keys are lost: a KV store is never persisted."

// resolveKV turns a KVStore name or id into its id.
func resolveKV(ctx context.Context, c *sdkkv.Client, project, environment, ref string) (string, error) {
	if _, err := uuid.Parse(ref); err == nil {
		return ref, nil
	}
	return cmdutil.ResolveRef("KV store", ref,
		func() iter.Seq2[*kvv1.KVStore, error] { return c.ListKVStores(ctx, project, environment) },
		(*kvv1.KVStore).GetKvStoreId, (*kvv1.KVStore).GetName)
}

var kvColumns = []cmdutil.Column[*kvv1.KVStore]{
	{Header: "ID", Value: func(k *kvv1.KVStore) string { return k.KvStoreId }},
	{Header: "NAME", Value: func(k *kvv1.KVStore) string { return k.Name }},
	{Header: "DISPLAY_NAME", Value: func(k *kvv1.KVStore) string { return k.DisplayName }},
	{Header: "PLAN", Value: func(k *kvv1.KVStore) string { return planName(k.Plan) }},
	{Header: "EVICTION", Value: func(k *kvv1.KVStore) string { return evictionName(k.EvictionPolicy) }},
	{Header: "STATUS", Value: func(k *kvv1.KVStore) string { return status.Label(k.GetStatus().GetPhase()) }},
	{Header: "REASON", Value: func(k *kvv1.KVStore) string { return k.GetStatus().GetReason() }},
	{Header: "ENDPOINT", Value: endpoint},
	{Header: "CREATED_AT", Value: func(k *kvv1.KVStore) string { return cmdutil.FormatTime(k.CreateTime) }},
}

func endpoint(k *kvv1.KVStore) string {
	e := k.GetStatus().GetEndpoint()
	if e == nil || e.Host == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", e.Host, e.Port)
}

func printKVStores(cmd *cobra.Command, kvs []*kvv1.KVStore) error {
	return cmdutil.PrintOutput(cmd, kvs, kvColumns)
}

// withResolved opens a client for one command run and resolves ref to the KVStore id.
func withResolved(f *cmdutil.Factory, cmd *cobra.Command, project, environment, ref string,
	run func(client *sdkkv.Client, id string) error,
) error {
	c, err := f.Client(cmd.Context())
	if err != nil {
		return err
	}
	defer c.Close()
	id, err := resolveKV(cmd.Context(), c.KV, project, environment, ref)
	if err != nil {
		return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
	}
	return run(c.KV, id)
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, name, displayName, plan, eviction string
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a KV store (provisioning continues in the background)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := parsePlan(plan)
			if err != nil {
				return err
			}
			req := &kvv1.CreateKVStoreRequest{ProjectId: project, EnvironmentId: environment, Name: name, DisplayName: displayName, Plan: p}
			if eviction != "" {
				if req.EvictionPolicy, err = parseEviction(eviction); err != nil {
					return err
				}
			}
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			kv, err := client.KV.CreateKVStore(cmd.Context(), req)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			if !wait.Wait || !cmdutil.Structured(cmd) {
				if err := cmdutil.PrintOutputOne(cmd, kv, kvColumns); err != nil || !wait.Wait {
					return err
				}
			}
			ctx, cancel := wait.Context(cmd.Context())
			defer cancel()
			done, err := cmdutil.AwaitResult(cmd, kv, func() (*kvv1.KVStore, error) {
				return client.KV.WaitKVStore(ctx, project, environment, kv.KvStoreId, 0)
			})
			if err != nil {
				return fmt.Errorf("waiting for KV store %s: %w", kv.KvStoreId, err)
			}
			if st := sdkkv.ResourceStatus(done); !status.Available(st) {
				return fmt.Errorf("KV store %s did not become available (%s)", kv.KvStoreId, status.Summary(st))
			}
			fmt.Fprintf(cmdutil.Notes(cmd), "KV store %s is available.\n", kv.KvStoreId)
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&name, "name", "", "unique name in the Environment (required): a DNS-1035 label; immutable")
	cmd.Flags().StringVar(&displayName, "display-name", "", "human-readable name (defaults to --name)")
	cmd.Flags().StringVar(&plan, "plan", "", "size: nano, small or medium (required)")
	cmd.Flags().StringVar(&eviction, "eviction-policy", "", "when memory is full: allkeys-lru (default), volatile-lru or noeviction")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("plan")
	wait.Add(cmd, "the KV store to become available")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show a KV store",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				kv, err := c.GetKVStore(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, kv, kvColumns)
			})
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
		Short: "List KV stores in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.KV.ListKVStores(cmd.Context(), project, environment), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return printKVStores(cmd, items)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newUpdateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, displayName, plan, eviction string
	var yes bool
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a KV store's display name, plan or eviction policy",
		Long: "Change only the settings whose flags are given. A new plan or eviction policy recreates the Valkey Pod,\n" +
			"which drops every key: a KV store is never persisted.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kv := &kvv1.KVStore{}
			mask := &fieldmaskpb.FieldMask{}
			flags := cmd.Flags()
			if flags.Changed("display-name") {
				kv.DisplayName = displayName
				mask.Paths = append(mask.Paths, "display_name")
			}
			recreates := false
			if flags.Changed("plan") {
				p, err := parsePlan(plan)
				if err != nil {
					return err
				}
				kv.Plan = p
				mask.Paths = append(mask.Paths, "plan")
				recreates = true
			}
			if flags.Changed("eviction-policy") {
				e, err := parseEviction(eviction)
				if err != nil {
					return err
				}
				kv.EvictionPolicy = e
				mask.Paths = append(mask.Paths, "eviction_policy")
				recreates = true
			}
			if len(mask.Paths) == 0 {
				return fmt.Errorf("no setting flag given: nothing to update")
			}
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				if recreates {
					ok, err := confirm(f, cmd, yes, fmt.Sprintf("Change KV store %q? Its Pod is recreated.%s", args[0], contentsLostNote))
					if err != nil || !ok {
						return err
					}
				}
				var updated *kvv1.KVStore
				err := cmdutil.RetryOnStale(cmd.Context(), func() error {
					current, err := c.GetKVStore(cmd.Context(), project, environment, id)
					if err != nil {
						return err
					}
					kv.Etag = current.Etag
					updated, err = c.UpdateKVStore(cmd.Context(), &kvv1.UpdateKVStoreRequest{
						ProjectId: project, EnvironmentId: environment, KvStoreId: id, Resource: kv, UpdateMask: mask,
					})
					return err
				})
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, updated, kvColumns)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&displayName, "display-name", "", "new display name (the name cannot be changed)")
	cmd.Flags().StringVar(&plan, "plan", "", "new plan: nano, small or medium (drops the contents)")
	cmd.Flags().StringVar(&eviction, "eviction-policy", "", "new policy: allkeys-lru, volatile-lru or noeviction (drops the contents)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

// confirm asks the question unless --yes, printing "Aborted." and returning false on a no.
func confirm(f *cmdutil.Factory, cmd *cobra.Command, yes bool, question string) (bool, error) {
	out := cmdutil.Notes(cmd)
	ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes, question)
	if err != nil {
		return false, err
	}
	if !ok {
		fmt.Fprintln(out, "Aborted.")
	}
	return ok, nil
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	var wait cmdutil.WaitFlags
	cmd := &cobra.Command{
		Use:   "delete <name-or-id>",
		Short: "Delete a KV store",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				ok, err := confirm(f, cmd, yes, fmt.Sprintf("Delete KV store %q?%s", args[0], contentsLostNote))
				if err != nil || !ok {
					return err
				}
				resp, err := c.DeleteKVStore(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				if err := cmdutil.PrintResult(cmd, resp, "Deleted KV store %s.\n", args[0]); err != nil {
					return err
				}
				if revs := resp.GetReferencingConfigRevisions(); len(revs) > 0 {
					fmt.Fprintf(cmdutil.Notes(cmd), "These ConfigRevisions still reference it, and a Pod that pins one will fail to start: %s\n", joinNames(revs))
				}
				return wait.Gone(cmd, "KV store", args[0], func(ctx context.Context) error {
					return c.WaitKVStoreDeleted(ctx, project, environment, id, 0)
				})
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	wait.Add(cmd, "the KV store to be gone")
	return cmd
}

func newStopCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "stop <name-or-id>",
		Short: "Stop a KV store; its contents are lost",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				ok, err := confirm(f, cmd, yes, fmt.Sprintf("Stop KV store %q?%s", args[0], contentsLostNote))
				if err != nil || !ok {
					return err
				}
				kv, err := c.StopKVStore(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, kv, kvColumns)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}

func newStartCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "start <name-or-id>",
		Short: "Start a stopped KV store (it comes back empty)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withResolved(f, cmd, project, environment, args[0], func(c *sdkkv.Client, id string) error {
				kv, err := c.StartKVStore(cmd.Context(), project, environment, id)
				if err != nil {
					return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
				}
				return cmdutil.PrintOutputOne(cmd, kv, kvColumns)
			})
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}
