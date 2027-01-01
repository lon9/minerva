// Package kv implements the `minerva kv` command tree (design doc cli-sdk-design.md 6.1/6.3 章) for
// the KV Service (Valkey). It is CLI-only UX (flag-to-request mapping, confirmation, output
// formatting) built on top of sdk/go/kv; it never calls gRPC directly.
//
// A KVStore keeps nothing on disk (ADR-0154), so stop, plan change and credential rotation all
// drop its contents. Every command that does that says so and asks first.
package kv

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// NewCommand builds the `minerva kv` command tree.
func NewCommand(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{
		Use:           "kv",
		Short:         "Manage in-memory KV stores (Valkey). Contents are never persisted",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newCreateCommand(f),
		newGetCommand(f),
		newListCommand(f),
		newUpdateCommand(f),
		newDeleteCommand(f),
		newStopCommand(f),
		newStartCommand(f),
		newConnectionCommand(f),
		newCredentialsCommand(f),
	)
	return root
}

// planNames is the CLI spelling of each concrete plan, in size order.
var planNames = []string{"nano", "small", "medium"}

func planName(p kvv1.KVPlan) string {
	if p == kvv1.KVPlan_KV_PLAN_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(p.String(), "KV_PLAN_"))
}

func parsePlan(s string) (kvv1.KVPlan, error) {
	if v, ok := kvv1.KVPlan_value["KV_PLAN_"+strings.ToUpper(s)]; ok && v != 0 {
		return kvv1.KVPlan(v), nil
	}
	return 0, fmt.Errorf("invalid --plan %q: want one of %s", s, strings.Join(planNames, ", "))
}

// evictionNames is the CLI spelling of each policy: Valkey's own maxmemory-policy names.
var evictionNames = []string{"allkeys-lru", "volatile-lru", "noeviction"}

func evictionName(p kvv1.KVEvictionPolicy) string {
	if p == kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(p.String(), "KV_EVICTION_POLICY_"), "_", "-"))
}

func parseEviction(s string) (kvv1.KVEvictionPolicy, error) {
	key := "KV_EVICTION_POLICY_" + strings.ToUpper(strings.ReplaceAll(s, "-", "_"))
	if v, ok := kvv1.KVEvictionPolicy_value[key]; ok && v != 0 {
		return kvv1.KVEvictionPolicy(v), nil
	}
	return 0, fmt.Errorf("invalid --eviction-policy %q: want one of %s", s, strings.Join(evictionNames, ", "))
}

func joinNames(names []string) string { return strings.Join(names, ", ") }
