package mcpadapter

import (
	"testing"

	_ "github.com/lon9/minerva/proto/paas/application/v1"
	_ "github.com/lon9/minerva/proto/paas/config/v1"
	_ "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// The names below are the read tools the ai service's Chat (and, in Phase 9,
// DesignArchitecture) allowlists. The ai package cannot import this one, so
// this test pins the names on the adapter side: a rename here must be followed
// by the allowlist, or the ai service fails closed at Connect.
func TestRegisterAll_exposesAiAllowlistReadToolsAsReadOnly(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"job_get_job",
		"job_list_jobs",
		"job_list_job_runs",
		"pub_sub_get_topic",
		"pub_sub_list_topics",
		"pub_sub_get_subscription",
		"pub_sub_list_subscriptions",
		"pub_sub_get_usage",
		"config_get_config_revision",
		"config_list_config_revisions",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}
