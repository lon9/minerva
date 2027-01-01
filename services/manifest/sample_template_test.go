package manifest

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	engine "github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/manifest/template"
)

// The template of apps/agent-orchestrator, with the parameters its README
// registers it with.
func TestAgentOrchestratorTemplate_Expands(t *testing.T) {
	raw, err := os.ReadFile("../../apps/agent-orchestrator/deploy/template.yaml")
	require.NoError(t, err)
	var params []template.Parameter
	for _, name := range []string{"app_image", "workspace_image", "workspace_plan", "llm_base_url", "llm_model", "repository"} {
		params = append(params, template.Parameter{Name: name, Type: template.String})
	}
	one := "1"
	for _, name := range []string{"llm_key_version", "github_token_version"} {
		params = append(params, template.Parameter{Name: name, Type: template.Integer, Default: &one})
	}
	checked, complete, err := template.Check(string(raw), params, 1<<20)
	require.NoError(t, err)
	require.False(t, complete)
	require.NoError(t, engine.CheckStructure(strings.NewReader(checked)))

	out, err := template.Expand(string(raw), params, map[string]string{
		"app_image": "zot/app@sha256:aa", "workspace_image": "zot/ws@sha256:bb", "workspace_plan": "medium",
		"llm_base_url": "https://llm.example/v1", "llm_model": "m", "repository": "owner/name",
		"github_token_version": "3",
	}, 1<<20)
	require.NoError(t, err)
	resources, err := engine.Parse(strings.NewReader(out))
	require.NoError(t, err)
	// The template names no Environment: the request's applies.
	resources, err = engine.ApplyEnvironment(resources, "dev")
	require.NoError(t, err)
	assert.Len(t, resources, 10)
	ordered, err := engine.Order(resources)
	require.NoError(t, err)
	var grants []engine.Kind
	for _, r := range ordered {
		if r.Kind.GrantsAccess() {
			grants = append(grants, r.Kind)
		}
	}
	assert.Equal(t, []engine.Kind{engine.KindServiceAccount, engine.KindRole, engine.KindRoleBinding, engine.KindWorkloadIdentityBinding}, grants)
	assert.Contains(t, out, "version: 3")
	assert.NotContains(t, out, "${")
}
