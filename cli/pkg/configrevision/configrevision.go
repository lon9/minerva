package configrevision

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

var revisionColumns = []cmdutil.Column[*configv1.ConfigRevision]{
	{Header: "NAME", Value: func(r *configv1.ConfigRevision) string { return r.Name }},
	{Header: "CONFIG", Value: func(r *configv1.ConfigRevision) string { return r.ConfigName }},
	{Header: "REVISION", Value: func(r *configv1.ConfigRevision) string { return fmt.Sprint(r.Revision) }},
	{Header: "DATA_KEYS", Value: func(r *configv1.ConfigRevision) string { return fmt.Sprint(len(r.Data)) }},
	{Header: "SECRET_REFS", Value: func(r *configv1.ConfigRevision) string { return fmt.Sprint(len(r.SecretRefs)) }},
	{Header: "DATABASE_REFS", Value: func(r *configv1.ConfigRevision) string { return fmt.Sprint(len(r.DatabaseRefs)) }},
	{Header: "KV_REFS", Value: func(r *configv1.ConfigRevision) string { return fmt.Sprint(len(r.KvRefs)) }},
	{Header: "CREATED_AT", Value: func(r *configv1.ConfigRevision) string { return cmdutil.FormatTime(r.CreateTime) }},
}

// parsePairs turns repeated NAME=VALUE flags into a map, splitting on the
// first '='. flag names the flag in error messages.
func parsePairs(flag string, pairs []string) (map[string]string, error) {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		name, value, ok := strings.Cut(p, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("invalid --%s %q: want NAME=VALUE", flag, p)
		}
		out[name] = value
	}
	return out, nil
}

// parseSecretRefs turns --secret-ref NAME=SECRET:VERSION into refs.
func parseSecretRefs(specs []string) ([]*configv1.SecretRef, error) {
	refs := make([]*configv1.SecretRef, 0, len(specs))
	for _, s := range specs {
		name, rest, ok := strings.Cut(s, "=")
		secret, version, ok2 := strings.Cut(rest, ":")
		n, err := strconv.ParseInt(version, 10, 32)
		if !ok || !ok2 || name == "" || secret == "" || err != nil || n < 1 {
			return nil, fmt.Errorf("invalid --secret-ref %q: want NAME=SECRET:VERSION, VERSION being a number of 1 or more", s)
		}
		refs = append(refs, &configv1.SecretRef{Name: name, Secret: secret, Version: int32(n)})
	}
	return refs, nil
}

// parseDatabaseRefs turns --database-ref NAME=DATABASE_ID:KEY into refs.
func parseDatabaseRefs(specs []string) ([]*configv1.DatabaseRef, error) {
	refs := make([]*configv1.DatabaseRef, 0, len(specs))
	for _, s := range specs {
		name, rest, ok := strings.Cut(s, "=")
		id, key, ok2 := strings.Cut(rest, ":")
		if !ok || !ok2 || name == "" || id == "" || key == "" {
			return nil, fmt.Errorf("invalid --database-ref %q: want NAME=DATABASE_ID:KEY (KEY is one of uri, host, port, dbname, user, password, ca.crt)", s)
		}
		refs = append(refs, &configv1.DatabaseRef{Name: name, DatabaseId: id, Key: key})
	}
	return refs, nil
}

// parseKVRefs turns --kv-ref NAME=KV_ID:KEY into refs.
func parseKVRefs(specs []string) ([]*configv1.KVRef, error) {
	refs := make([]*configv1.KVRef, 0, len(specs))
	for _, s := range specs {
		name, rest, ok := strings.Cut(s, "=")
		id, key, ok2 := strings.Cut(rest, ":")
		if !ok || !ok2 || name == "" || id == "" || key == "" {
			return nil, fmt.Errorf("invalid --kv-ref %q: want NAME=KV_ID:KEY (KEY is one of uri, host, port, password, ca.crt)", s)
		}
		refs = append(refs, &configv1.KVRef{Name: name, KvStoreId: id, Key: key})
	}
	return refs, nil
}

// checkDistinctKeys mirrors the server rule that a name appears in only one
// of data, secret refs, database refs and KV refs, so the mistake fails before the round trip.
func checkDistinctKeys(data map[string]string, secretRefs []*configv1.SecretRef, refs []*configv1.DatabaseRef, kvRefs []*configv1.KVRef) error {
	seen := map[string]string{}
	add := func(name, where string) error {
		if prev, dup := seen[name]; dup {
			return fmt.Errorf("%s appears in both %s and %s; a name may be set only once", name, prev, where)
		}
		seen[name] = where
		return nil
	}
	for k := range data {
		if err := add(k, "--data"); err != nil {
			return err
		}
	}
	for _, r := range secretRefs {
		if err := add(r.Name, "--secret-ref"); err != nil {
			return err
		}
	}
	for _, r := range refs {
		if err := add(r.Name, "--database-ref"); err != nil {
			return err
		}
	}
	for _, r := range kvRefs {
		if err := add(r.Name, "--kv-ref"); err != nil {
			return err
		}
	}
	return nil
}

func newCreateCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var data, secretRefSpecs, dbRefs, kvRefSpecs []string
	cmd := &cobra.Command{
		Use:   "create <config-name>",
		Short: "Create the next immutable revision of a config",
		Long: "Create the next revision of the named config. A new name starts at revision 1.\n" +
			"Pass the printed revision name to --config of `releases create` or `functions deploy`.\n" +
			"Secret values are not given here: store them with `secrets versions add` and reference a version with --secret-ref.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dataMap, err := parsePairs("data", data)
			if err != nil {
				return err
			}
			secretRefs, err := parseSecretRefs(secretRefSpecs)
			if err != nil {
				return err
			}
			refs, err := parseDatabaseRefs(dbRefs)
			if err != nil {
				return err
			}
			kvRefs, err := parseKVRefs(kvRefSpecs)
			if err != nil {
				return err
			}
			if len(dataMap)+len(secretRefs)+len(refs)+len(kvRefs) == 0 {
				return fmt.Errorf("give at least one of --data, --secret-ref, --database-ref or --kv-ref")
			}
			if err := checkDistinctKeys(dataMap, secretRefs, refs, kvRefs); err != nil {
				return err
			}

			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			rev, err := client.Config.CreateConfigRevision(cmd.Context(), &configv1.CreateConfigRevisionRequest{
				ProjectId: project, EnvironmentId: environment, ConfigName: args[0],
				Data: dataMap, SecretRefs: secretRefs, DatabaseRefs: refs, KvRefs: kvRefs,
			})
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, rev, "Created config revision %s.\n", rev.Name)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringArrayVar(&data, "data", nil, "non-secret NAME=VALUE (repeatable)")
	cmd.Flags().StringArrayVar(&secretRefSpecs, "secret-ref", nil, "expose a secret version as NAME=SECRET:VERSION (repeatable). The value is copied now, with your own secret.versions.access permission")
	cmd.Flags().StringArrayVar(&dbRefs, "database-ref", nil, "expose a Database credential as NAME=DATABASE_ID:KEY (repeatable)")
	cmd.Flags().StringArrayVar(&kvRefSpecs, "kv-ref", nil, "expose a KVStore connection value as NAME=KV_ID:KEY (repeatable; KEY is uri, host, port, password or ca.crt). The store's contents are lost when it restarts or its password is rotated")
	return cmd
}

func newGetCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	cmd := &cobra.Command{
		Use:   "get <revision-name>",
		Short: "Show a config revision (non-secret data and references; never secret values)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			rev, err := client.Config.GetConfigRevision(cmd.Context(), project, environment, args[0])
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			format, err := cmdutil.OutputFormat(cmd)
			if err != nil {
				return err
			}
			if format != cmdutil.FormatTable {
				return cmdutil.PrintOne(cmd.OutOrStdout(), format, rev, revisionColumns)
			}
			printDetail(cmd, rev)
			return nil
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	return cmd
}

// printDetail lists each key with its source; secret values are not known to
// the client, so only the secret and version appear.
func printDetail(cmd *cobra.Command, rev *configv1.ConfigRevision) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Name:     %s\nConfig:   %s\nRevision: %d\nCreated:  %s\n",
		rev.Name, rev.ConfigName, rev.Revision, cmdutil.FormatTime(rev.CreateTime))
	fmt.Fprintln(out)
	rows := []string{}
	for k, v := range rev.Data {
		rows = append(rows, fmt.Sprintf("%s\tdata\t%s", k, v))
	}
	for _, r := range rev.SecretRefs {
		rows = append(rows, fmt.Sprintf("%s\tsecret\t%s:%d", r.Name, r.Secret, r.Version))
	}
	for _, r := range rev.DatabaseRefs {
		rows = append(rows, fmt.Sprintf("%s\tdatabase\t%s:%s", r.Name, r.DatabaseId, r.Key))
	}
	for _, r := range rev.KvRefs {
		rows = append(rows, fmt.Sprintf("%s\tkv\t%s:%s", r.Name, r.KvStoreId, r.Key))
	}
	sort.Strings(rows)
	fmt.Fprintln(out, "NAME\tSOURCE\tVALUE")
	for _, r := range rows {
		fmt.Fprintln(out, r)
	}
}

func newListCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment, configName string
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List config revisions in an Environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.Client(cmd.Context())
			if err != nil {
				return err
			}
			defer client.Close()

			items, err := cmdutil.Collect(client.Config.ListConfigRevisions(cmd.Context(), project, environment, configName), limit)
			if err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintOutput(cmd, items, revisionColumns)
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().StringVar(&configName, "config-name", "", "list only the revisions of this config")
	cmd.Flags().IntVar(&limit, "limit", 0, "maximum number of results (0 = unlimited)")
	return cmd
}

func newDeleteCommand(f *cmdutil.Factory) *cobra.Command {
	var project, environment string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <revision-name>",
		Short: "Permanently delete a config revision and the secret values copied for it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmdutil.Notes(cmd)
			ok, err := cmdutil.Confirm(f.IOStreams.In, out, f.IsInteractive(), yes,
				fmt.Sprintf("Delete config revision %q and its secret values? This cannot be undone.", args[0]))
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

			if err := client.Config.DeleteConfigRevision(cmd.Context(), project, environment, args[0]); err != nil {
				return cmdutil.FriendlyError(err, cmdutil.Verbose(cmd))
			}
			return cmdutil.PrintResult(cmd, &configv1.DeleteConfigRevisionResponse{}, "Deleted config revision %s.\n", args[0])
		},
	}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
